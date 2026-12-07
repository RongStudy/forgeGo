// Package resilience provides opt-in, process-local HTTP admission and circuit breakers.
package resilience

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"sync"
	"time"

	client "github.com/RongStudy/forgeGo/toolkit/httpclient"
)

// ErrAdmissionRejected indicates that a gate could not admit an attempt.
var ErrAdmissionRejected = errors.New("httpclient resilience: admission rejected")

// Gate admits one HTTP attempt. A non-nil release function from a successful
// acquisition releases its permit and must be called by the caller.
type Gate interface {
	Acquire(context.Context, client.AttemptInfo) (release func(), err error)
}

// GateFunc adapts a function to Gate.
type GateFunc func(context.Context, client.AttemptInfo) (release func(), err error)

// Acquire delegates admission to f.
func (f GateFunc) Acquire(ctx context.Context, info client.AttemptInfo) (func(), error) {
	return f(ctx, info)
}

// GateScope determines which attempts share admission limits.
type GateScope string

const (
	ScopeClient   GateScope = "client"
	ScopeHostname GateScope = "hostname"
	ScopeOrigin   GateScope = "origin"
)

// TokenBucketConfig configures rate, burst and bounded waiting for a gate.
type TokenBucketConfig struct {
	Rate                       float64
	Burst, MaxWaiters, MaxKeys int
	WaitLimit, IdleTTL         time.Duration
	Scope                      GateScope
}

// ConcurrencyConfig configures in-flight and bounded waiting limits for a gate.
type ConcurrencyConfig struct {
	Limit, MaxWaiters, MaxKeys int
	WaitLimit, IdleTTL         time.Duration
	Scope                      GateScope
}

type gateConfig struct {
	cap, waiters, keys int
	wait, ttl          time.Duration
	scope              GateScope
	rate               float64
}
type gate struct {
	cfg     gateConfig
	mu      sync.Mutex
	states  map[string]*pool
	waiters int
}
type pool struct {
	tokens            float64
	last, lastUsed    time.Time
	inFlight, waiters int
	changed           chan struct{}
}

// NewTokenBucket creates a concurrency-safe rate gate with Rate tokens per second.
func NewTokenBucket(cfg TokenBucketConfig) (Gate, error) {
	if cfg.Rate <= 0 || math.IsNaN(cfg.Rate) || math.IsInf(cfg.Rate, 0) {
		return nil, errors.New("httpclient resilience: invalid rate")
	}
	return newGate(gateConfig{cfg.Burst, cfg.MaxWaiters, cfg.MaxKeys, cfg.WaitLimit, cfg.IdleTTL, cfg.Scope, cfg.Rate})
}

// NewConcurrencyGate creates a gate that limits concurrent attempts.
func NewConcurrencyGate(cfg ConcurrencyConfig) (Gate, error) {
	return newGate(gateConfig{cfg.Limit, cfg.MaxWaiters, cfg.MaxKeys, cfg.WaitLimit, cfg.IdleTTL, cfg.Scope, 0})
}
func newGate(cfg gateConfig) (Gate, error) {
	if cfg.scope == "" {
		cfg.scope = ScopeClient
	}
	if cfg.scope == ScopeClient {
		cfg.keys = 1
	}
	if cfg.cap <= 0 || cfg.waiters < 0 || cfg.keys <= 0 || cfg.wait < 0 || cfg.ttl < 0 || cfg.scope != ScopeClient && (cfg.ttl <= 0 || cfg.scope != ScopeHostname && cfg.scope != ScopeOrigin) {
		return nil, errors.New("httpclient resilience: invalid gate configuration")
	}
	return &gate{cfg: cfg, states: map[string]*pool{}}, nil
}

func (g *gate) key(a client.AttemptInfo) (string, error) {
	if g.cfg.scope == ScopeClient {
		return "", nil
	}
	u, err := url.Parse(a.Origin)
	if err != nil || u.Host == "" {
		return "", ErrAdmissionRejected
	}
	if g.cfg.scope == ScopeHostname {
		return u.Hostname(), nil
	}
	return a.Origin, nil
}

func (g *gate) Acquire(ctx context.Context, a client.AttemptInfo) (func(), error) {
	k, err := g.key(a)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := time.Now()
	deadline := now.Add(g.cfg.wait)
	g.mu.Lock()
	p := g.states[k]
	if p == nil {
		if len(g.states) >= g.cfg.keys && g.cfg.ttl > 0 {
			for key, old := range g.states {
				if old.inFlight == 0 && old.waiters == 0 && now.Sub(old.lastUsed) >= g.cfg.ttl {
					delete(g.states, key)
				}
			}
		}
		if len(g.states) >= g.cfg.keys {
			g.mu.Unlock()
			return nil, ErrAdmissionRejected
		}
		p = &pool{tokens: float64(g.cfg.cap), last: now, lastUsed: now, changed: make(chan struct{})}
		g.states[k] = p
	}
	queued := false
	defer func() {
		if queued {
			g.mu.Lock()
			g.waiters--
			p.waiters--
			p.lastUsed = time.Now()
			g.mu.Unlock()
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			g.mu.Unlock()
			return nil, err
		}
		now = time.Now()
		p.lastUsed = now
		if queued && !now.Before(deadline) {
			g.mu.Unlock()
			return nil, ErrAdmissionRejected
		}
		d := deadline.Sub(now)
		if g.cfg.rate > 0 {
			p.tokens = min(float64(g.cfg.cap), p.tokens+now.Sub(p.last).Seconds()*g.cfg.rate)
			p.last = now
			if p.tokens >= 1 {
				p.tokens--
				g.mu.Unlock()
				return nil, nil
			}
			needed := (1 - p.tokens) / g.cfg.rate
			if needed < d.Seconds() {
				d = max(time.Nanosecond, time.Duration(needed*float64(time.Second)))
			}
		} else if p.inFlight < g.cfg.cap {
			p.inFlight++
			g.mu.Unlock()
			return sync.OnceFunc(func() {
				g.mu.Lock()
				defer g.mu.Unlock()
				p.inFlight--
				p.lastUsed = time.Now()
				close(p.changed)
				p.changed = make(chan struct{})
			}), nil
		}
		if d <= 0 || !queued && g.waiters >= g.cfg.waiters {
			g.mu.Unlock()
			return nil, ErrAdmissionRejected
		}
		if !queued {
			queued = true
			g.waiters++
			p.waiters++
		}
		ch := p.changed
		g.mu.Unlock()
		timer := time.NewTimer(d)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-ch:
			timer.Stop()
		case <-timer.C:
		}
		g.mu.Lock()
	}
}

// WithGate acquires before sending and releases on terminal response read/close.
func WithGate(g Gate) client.AttemptMiddleware {
	return func(next client.AttemptFunc) client.AttemptFunc {
		if g == nil {
			return nil
		}
		return func(req *http.Request, a client.AttemptInfo) (*http.Response, error) {
			release, err := g.Acquire(req.Context(), a)
			if err != nil {
				return nil, err
			}
			// Until ownership moves to the response body, any exit, including a
			// panic from next, must give the permit back.
			owned := release != nil
			defer func() {
				if owned {
					release()
				}
			}()
			res, err := next(req, a)
			if release == nil {
				return res, err
			}
			if err != nil || res == nil || res.Body == nil || res.Body == http.NoBody {
				return res, err
			}
			b := &permitBody{ReadCloser: res.Body}
			b.release = sync.OnceFunc(func() { release() })
			b.mu.Lock()
			b.stop = context.AfterFunc(req.Context(), b.done)
			b.mu.Unlock()
			res.Body = b
			owned = false
			return res, nil
		}
	}
}

type permitBody struct {
	io.ReadCloser
	release func()
	mu      sync.Mutex
	stop    func() bool
}

func (b *permitBody) done() { b.mu.Lock(); b.stop(); b.mu.Unlock(); b.release() }
func (b *permitBody) Read(p []byte) (int, error) {
	n, e := b.ReadCloser.Read(p)
	if e != nil {
		b.done()
	}
	return n, e
}
func (b *permitBody) Close() error { defer b.done(); return b.ReadCloser.Close() }
