package httpclient

import (
	"context"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// AttemptInfo identifies one managed attempt, not a native wire transmission.
type AttemptInfo struct {
	Number         int
	Method, Origin string
}

// AttemptResult is a body-free view of an attempt.
type AttemptResult struct {
	Attempt AttemptInfo
	Meta    ResponseMeta
	Err     error
}

// RetryCondition can narrow the built-in retry eligibility.
type RetryCondition func(context.Context, AttemptResult) bool

// RetryDelay supplies an alternative local backoff within the policy bounds.
type RetryDelay func(context.Context, AttemptResult) (time.Duration, error)

// RetryPolicy controls Toolkit retries, independently of native transport recovery.
type RetryPolicy struct {
	Enabled                                                            bool
	MaxAttempts                                                        int
	InitialInterval, MaxInterval                                       time.Duration
	Multiplier                                                         float64
	Jitter                                                             bool
	Statuses                                                           []int
	TransientNetworkErrors, RespectRetryAfter, AllowKeyedNonIdempotent bool
	Condition                                                          RetryCondition
	Delay                                                              RetryDelay
}

// DefaultRetryPolicy returns disabled application retries with safe opt-in settings.
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{MaxAttempts: 3, InitialInterval: 200 * time.Millisecond, MaxInterval: 2 * time.Second, Multiplier: 2, Jitter: true,
		Statuses: []int{408, 429, 502, 503, 504}, TransientNetworkErrors: true, RespectRetryAfter: true}
}

func validateRetry(p RetryPolicy) error {
	if p.MaxAttempts < 1 || p.MaxAttempts > 10 {
		return invalidConfig("retry.max_attempts")
	}
	if p.InitialInterval <= 0 {
		return invalidConfig("retry.initial_interval")
	}
	if p.MaxInterval < p.InitialInterval {
		return invalidConfig("retry.max_interval")
	}
	if p.Multiplier < 1 || math.IsNaN(p.Multiplier) || math.IsInf(p.Multiplier, 0) {
		return invalidConfig("retry.multiplier")
	}
	for _, status := range p.Statuses {
		if status < 400 || status > 599 {
			return invalidConfig("retry.statuses")
		}
	}
	return nil
}

// WithRetryPolicy replaces the client's effective retry policy.
func WithRetryPolicy(policy RetryPolicy) Option {
	policy.Statuses = slices.Clone(policy.Statuses)
	return Option{func(o *clientOptions) error {
		if o.retry != nil {
			return invalidConfig("retry policy option")
		}
		if err := validateRetry(policy); err != nil {
			return err
		}
		o.retry = &policy
		return nil
	}}
}

// WithRetry overrides the policy for one operation without bypassing replay checks.
func WithRetry(policy RetryPolicy) CallOption {
	policy.Statuses = slices.Clone(policy.Statuses)
	return CallOption{func(o *callOptions) error {
		if o.retry != nil {
			return invalidConfig("call retry policy")
		}
		if err := validateRetry(policy); err != nil {
			return err
		}
		o.retry = &policy
		return nil
	}}
}

// WithIdempotencyKey sends the standard idempotency key. It leaves the Toolkit
// retry policy unchanged. The Go transport can use the key when deciding
// whether to replay a request, even with Toolkit retries disabled. The
// receiving service is responsible for deduplicating operations.
func WithIdempotencyKey(key string) CallOption { return withKey("Idempotency-Key", key) }

// WithLegacyIdempotencyKey sends the legacy X-Idempotency-Key header with the
// same retry and delivery semantics as WithIdempotencyKey.
func WithLegacyIdempotencyKey(key string) CallOption { return withKey("X-Idempotency-Key", key) }

func withKey(name, key string) CallOption {
	return CallOption{func(o *callOptions) error {
		if o.keyName != "" || len(key) == 0 || len(key) > 255 {
			return invalidConfig("idempotency key")
		}
		for i := range len(key) {
			if key[i] < 33 || key[i] > 126 {
				return invalidConfig("idempotency key")
			}
		}
		o.keyName, o.key = name, key
		return nil
	}}
}

// RetryPhase distinguishes a scheduled retry from the beginning of its next attempt.
type RetryPhase string

const (
	RetryScheduled RetryPhase = "scheduled"
	RetryStarted   RetryPhase = "started"
)

// RetryEvent describes an attempt that was scheduled or has just started.
type RetryEvent struct {
	Phase    RetryPhase
	Previous AttemptResult
	Next     int
	Delay    time.Duration
}

// RetryHook observes retries without modifying requests or the retry decision.
type RetryHook func(context.Context, RetryEvent)

// WithRetryHook registers a synchronous, concurrency-safe retry observer.
func WithRetryHook(h RetryHook) Option {
	return register(h, func(o *clientOptions) *[]RetryHook { return &o.retryHooks })
}

// ErrRetryExhausted means that an otherwise eligible retry ran out of budget.
var ErrRetryExhausted = errors.New("httpclient: eligible retry budget exhausted")

// RetryError retains the final classified error without rendering its cause.
type RetryError struct{ cause error }

func newRetryError(err error, s []AttemptSummary) *RetryError {
	if e, ok := errors.AsType[*Error](err); ok && len(e.meta.summaries) == 0 {
		e.meta.summaries = slices.Clone(s)
	}
	return &RetryError{err}
}
func (e *RetryError) Error() string        { return ErrRetryExhausted.Error() }
func (e *RetryError) GoString() string     { return e.Error() }
func (e *RetryError) Unwrap() error        { return e.cause }
func (e *RetryError) Is(target error) bool { return target == ErrRetryExhausted }

func retryable(p RetryPolicy, ctx context.Context, result AttemptResult, req *http.Request, keyed bool) bool {
	if !p.Enabled || p.MaxAttempts <= 1 || ctx.Err() != nil || hasBody(req) && req.GetBody == nil {
		return false
	}
	switch req.Method {
	case "", http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPut, http.MethodDelete:
	default:
		if !keyed || !p.AllowKeyedNonIdempotent {
			return false
		}
	}
	ok := result.Err == nil && slices.Contains(p.Statuses, result.Meta.StatusCode)
	if result.Err != nil && p.TransientNetworkErrors && result.Meta.StatusCode == 0 {
		ok = transientNetworkError(result.Err)
	}
	return ok && (p.Condition == nil || p.Condition(ctx, result))
}

func transientNetworkError(err error) bool {
	switch classify(err, KindTransport) {
	case KindTimeout:
		return true
	case KindDNS:
		e, found := errors.AsType[*net.DNSError](err)
		return found && !e.IsNotFound && (e.IsTemporary || e.IsTimeout)
	case KindConnect, KindTransport:
		return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) ||
			errors.Is(err, syscall.EPIPE) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
	}
	return false
}

// decimalSeconds reports whether v is syntactically a non-empty run of ASCII
// digits, so overflow can be told apart from malformed input.
func decimalSeconds(v string) bool {
	if v == "" {
		return false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return false
		}
	}
	return true
}

func retryDelay(p RetryPolicy, ctx context.Context, result AttemptResult) (time.Duration, error) {
	bound := float64(p.MaxInterval)
	d := p.MaxInterval
	if local := float64(p.InitialInterval) * math.Pow(p.Multiplier, float64(result.Attempt.Number-1)); local < bound {
		d = time.Duration(local)
	}
	if p.Jitter {
		d = d/2 + time.Duration(rand.Int64N(max(1, int64(d/2))))
	}
	if p.Delay != nil {
		var err error
		d, err = p.Delay(ctx, result)
		if err != nil {
			return 0, err
		}
		if d < 0 || d > p.MaxInterval {
			return 0, invalidConfig("retry delay")
		}
	}
	if p.RespectRetryAfter {
		v := strings.TrimSpace(result.Meta.headers.Get("Retry-After"))
		if decimalSeconds(v) {
			// A well-formed delta-seconds value too large for uint64 still
			// asks for far more than any budget; do not retry early.
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil || n > uint64(p.MaxInterval/time.Second) {
				return p.MaxInterval, ErrRetryExhausted
			}
			d = max(d, time.Duration(n)*time.Second)
		} else if at, err := http.ParseTime(v); err == nil {
			d = max(d, time.Until(at))
		}
	}
	if d > p.MaxInterval {
		return d, ErrRetryExhausted
	}
	if deadline, ok := ctx.Deadline(); ok && d >= time.Until(deadline) {
		return d, ErrRetryExhausted
	}
	return d, nil
}
