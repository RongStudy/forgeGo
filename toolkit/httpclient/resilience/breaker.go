package resilience

import (
	"context"
	"errors"
	"math"
	"net/http"
	"sync"
	"time"

	client "github.com/RongStudy/forgeGo/toolkit/httpclient"
	"github.com/RongStudy/forgeGo/toolkit/httpclient/internal/attempt"
)

// ErrCircuitOpen indicates an open circuit or an exhausted half-open probe budget.
var ErrCircuitOpen = errors.New("httpclient resilience: circuit open")

// BreakerState is the current admission state of a circuit breaker.
type BreakerState string

const (
	BreakerClosed   BreakerState = "closed"
	BreakerOpen     BreakerState = "open"
	BreakerHalfOpen BreakerState = "half_open"
)

// BreakerConfig selects either a consecutive-failure threshold or a sample window.
type BreakerConfig struct {
	ConsecutiveFailures, WindowSize, MinSamples, HalfOpenMax int
	FailureRatio                                             float64
	OpenFor                                                  time.Duration
	IsFailure                                                func(client.AttemptResult) bool
	// OnChange runs outside the state lock and must be safe for concurrent calls.
	// Notifications may arrive out of order across goroutines.
	OnChange func(from, to BreakerState)
}

// Breaker is a concurrency-safe process-local circuit breaker. Do not copy it.
type Breaker struct {
	cfg                                         BreakerConfig
	mu                                          sync.Mutex
	state                                       BreakerState
	since                                       time.Time
	generation                                  uint64
	active, consecutive, pos, samples, failures int
	window                                      []bool
}

// NewBreaker creates a closed circuit breaker. HalfOpenMax defaults to one.
func NewBreaker(cfg BreakerConfig) (*Breaker, error) {
	if cfg.HalfOpenMax == 0 {
		cfg.HalfOpenMax = 1
	}
	if cfg.OpenFor <= 0 || cfg.HalfOpenMax < 1 || cfg.ConsecutiveFailures < 0 || cfg.WindowSize < 0 || cfg.WindowSize > 10000 || (cfg.ConsecutiveFailures > 0) == (cfg.WindowSize > 0) ||
		cfg.WindowSize > 0 && (cfg.MinSamples <= 0 || cfg.MinSamples > cfg.WindowSize || cfg.FailureRatio <= 0 || cfg.FailureRatio > 1 || math.IsNaN(cfg.FailureRatio)) {
		return nil, errors.New("httpclient resilience: invalid breaker configuration")
	}
	return &Breaker{cfg: cfg, state: BreakerClosed, window: make([]bool, cfg.WindowSize)}, nil
}

func (b *Breaker) change(next BreakerState) func() {
	prev := b.state
	if next == prev {
		return nil
	}
	b.state = next
	b.since = time.Now()
	b.generation++
	b.active, b.pos, b.samples, b.failures, b.consecutive = 0, 0, 0, 0, 0
	if f := b.cfg.OnChange; f != nil {
		return func() { f(prev, next) }
	}
	return nil
}

func (b *Breaker) refresh() func() {
	if b.state == BreakerOpen && time.Since(b.since) >= b.cfg.OpenFor {
		return b.change(BreakerHalfOpen)
	}
	return nil
}

// State returns the current state and advances an expired open circuit to half-open.
func (b *Breaker) State() BreakerState {
	b.mu.Lock()
	f := b.refresh()
	s := b.state
	b.mu.Unlock()
	if f != nil {
		f()
	}
	return s
}
func (b *Breaker) start() (uint64, error) {
	b.mu.Lock()
	notify := b.refresh()
	if b.state == BreakerOpen || b.state == BreakerHalfOpen && b.active >= b.cfg.HalfOpenMax {
		b.mu.Unlock()
		return 0, ErrCircuitOpen
	}
	if b.state == BreakerHalfOpen {
		b.active++
	}
	generation := b.generation
	b.mu.Unlock()
	if notify != nil {
		delivered := false
		defer func() {
			if !delivered {
				b.complete(generation, false, true)
			}
		}()
		notify()
		delivered = true
	}
	return generation, nil
}
func (b *Breaker) complete(g uint64, fail, ignore bool) {
	b.mu.Lock()
	var f func()
	defer func() {
		b.mu.Unlock()
		if f != nil {
			f()
		}
	}()
	if b.generation != g {
		return
	}
	if b.state == BreakerHalfOpen {
		b.active--
		if ignore {
			return
		}
		if fail {
			f = b.change(BreakerOpen)
		} else {
			f = b.change(BreakerClosed)
		}
		return
	}
	if ignore {
		return
	}
	if b.cfg.ConsecutiveFailures > 0 {
		if fail {
			b.consecutive++
		} else {
			b.consecutive = 0
		}
		if b.consecutive >= b.cfg.ConsecutiveFailures {
			f = b.change(BreakerOpen)
		}
		return
	}
	if b.samples < len(b.window) {
		b.samples++
	} else if b.window[b.pos] {
		b.failures--
	}
	b.window[b.pos] = fail
	b.pos = (b.pos + 1) % len(b.window)
	if fail {
		b.failures++
	}
	if b.samples >= b.cfg.MinSamples && float64(b.failures)/float64(b.samples) >= b.cfg.FailureRatio {
		f = b.change(BreakerOpen)
	}
}

// WithBreaker checks each Toolkit attempt and records its outcome through
// response headers. A Toolkit retry samples the breaker again. Transport
// recovery within an attempt and later body reads are not separate samples.
func WithBreaker(b *Breaker) client.AttemptMiddleware {
	return func(next client.AttemptFunc) client.AttemptFunc {
		if b == nil {
			return nil
		}
		return func(req *http.Request, a client.AttemptInfo) (*http.Response, error) {
			g, err := b.start()
			if err != nil {
				return nil, err
			}
			at := time.Now()
			// A panic in the downstream chain or in IsFailure must not leak the
			// half-open slot (the breaker would then reject every request forever).
			// Release it as an ignored outcome and let the panic continue.
			completed := false
			defer func() {
				if !completed {
					b.complete(g, false, true)
				}
			}()
			res, err := next(req, a)
			m := client.ResponseMeta{Attempts: a.Number, Method: a.Method, Origin: a.Origin, Duration: time.Since(at)}
			if res != nil {
				m.StatusCode = res.StatusCode
				m.Protocol = res.Proto
			}
			localCancellation := req.Context().Err() != nil && !errors.Is(err, attempt.ErrDownstreamTimeout)
			ignore := localCancellation || errors.Is(err, context.Canceled) || errors.Is(err, ErrAdmissionRejected) || errors.Is(err, ErrCircuitOpen)
			if e, ok := errors.AsType[*client.Error](err); ok {
				switch e.Kind() {
				case client.KindPolicy, client.KindRequest, client.KindAuth, client.KindEncode, client.KindDecode, client.KindBodyRead, client.KindLimit, client.KindHook:
					ignore = true
				}
			}
			fail := err != nil || m.StatusCode >= 500
			if b.cfg.IsFailure != nil && !ignore {
				fail = b.cfg.IsFailure(client.AttemptResult{Attempt: a, Meta: m, Err: err})
			}
			completed = true
			b.complete(g, fail, ignore)
			return res, err
		}
	}
}
