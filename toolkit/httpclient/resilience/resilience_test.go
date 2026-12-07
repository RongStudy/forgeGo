package resilience

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	hc "github.com/RongStudy/forgeGo/toolkit/httpclient"
)

type stub func(*http.Request) (*http.Response, error)

func (f stub) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func shutdownClient(t *testing.T, c *hc.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 2*time.Second)
	defer cancel()
	if err := c.Shutdown(ctx); err != nil {
		t.Errorf("shutdown client: %v", err)
	}
}

func TestGateCountsResponseLifetimes(t *testing.T) {
	g, e := NewConcurrencyGate(ConcurrencyConfig{Limit: 1})
	if e != nil {
		t.Fatal(e)
	}
	c, e := hc.New(hc.DefaultConfig(), hc.WithAttemptMiddleware(WithGate(g)), hc.WithRoundTripper(stub(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("data"))}, nil
	})))
	if e != nil {
		t.Fatal(e)
	}
	defer shutdownClient(t, c)
	request := func() *http.Request {
		r, e := c.NewRequest(t.Context(), "GET", "https://fixture.test")
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	res, e := c.Stream(request())
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			t.Error(err)
		}
	}()
	if _, e := c.Stream(request()); !errors.Is(e, ErrAdmissionRejected) {
		t.Fatalf("gate released at headers: %v", e)
	}
	if _, e := io.ReadAll(res.Body); e != nil {
		t.Fatal(e)
	}
	if _, _, e := c.DoText(request()); e != nil {
		t.Fatal(e)
	}
}

func TestTokenAndCircuitState(t *testing.T) {
	g, e := NewTokenBucket(TokenBucketConfig{Rate: 0.1, Burst: 1})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = g.Acquire(t.Context(), hc.AttemptInfo{}); e != nil {
		t.Fatal(e)
	}
	if _, e = g.Acquire(t.Context(), hc.AttemptInfo{}); !errors.Is(e, ErrAdmissionRejected) {
		t.Fatal(e)
	}
	var changes []BreakerState
	b, e := NewBreaker(BreakerConfig{ConsecutiveFailures: 1, OpenFor: time.Second, OnChange: func(_, to BreakerState) { changes = append(changes, to) }})
	if e != nil {
		t.Fatal(e)
	}
	generation, e := b.start()
	if e != nil {
		t.Fatal(e)
	}
	b.complete(generation, true, false)
	if _, e = b.start(); !errors.Is(e, ErrCircuitOpen) {
		t.Fatal(e)
	}
	b.mu.Lock()
	b.since = time.Now().Add(-2 * time.Second)
	b.mu.Unlock()
	probe, e := b.start()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = b.start(); !errors.Is(e, ErrCircuitOpen) {
		t.Fatal(e)
	}
	b.complete(probe, false, false)
	if b.State() != BreakerClosed || len(changes) != 3 {
		t.Fatalf("states: %v", changes)
	}
}

func TestBreakerDiscardsLateHalfOpenProbe(t *testing.T) {
	b, err := NewBreaker(BreakerConfig{ConsecutiveFailures: 1, OpenFor: time.Minute, HalfOpenMax: 2})
	if err != nil {
		t.Fatal(err)
	}
	generation, err := b.start()
	if err != nil {
		t.Fatal(err)
	}
	b.complete(generation, true, false)
	b.mu.Lock()
	b.since = time.Now().Add(-b.cfg.OpenFor)
	b.mu.Unlock()
	first, err := b.start()
	if err != nil {
		t.Fatal(err)
	}
	second, err := b.start()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.start(); !errors.Is(err, ErrCircuitOpen) {
		t.Fatalf("accepted a probe beyond HalfOpenMax: %v", err)
	}
	b.complete(first, false, false)
	b.complete(second, true, false)
	if b.State() != BreakerClosed {
		t.Fatal("a probe from a previous half-open generation reopened the circuit")
	}
}

// A panic below the breaker must release the half-open probe slot; otherwise
// HalfOpenMax=1 rejects every later request until the process restarts.
func TestBreakerReleasesHalfOpenSlotOnPanic(t *testing.T) {
	b, e := NewBreaker(BreakerConfig{ConsecutiveFailures: 1, OpenFor: time.Second})
	if e != nil {
		t.Fatal(e)
	}
	g, e := b.start()
	if e != nil {
		t.Fatal(e)
	}
	b.complete(g, true, false)
	b.mu.Lock()
	b.since = time.Now().Add(-2 * time.Second)
	b.mu.Unlock()
	if b.State() != BreakerHalfOpen {
		t.Fatalf("state %v", b.State())
	}
	panicking := WithBreaker(b)(func(*http.Request, hc.AttemptInfo) (*http.Response, error) { panic("boom") })
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("panic was swallowed")
			}
		}()
		_, _ = panicking(&http.Request{}, hc.AttemptInfo{})
	}()
	probe, e := b.start()
	if e != nil {
		t.Fatalf("half-open slot leaked after panic: %v", e)
	}
	b.complete(probe, false, false)
	if b.State() != BreakerClosed {
		t.Fatalf("state %v", b.State())
	}
}

func TestBreakerReleasesProbeWhenTransitionCallbackPanics(t *testing.T) {
	b, err := NewBreaker(BreakerConfig{ConsecutiveFailures: 1, OpenFor: time.Minute, OnChange: func(_, to BreakerState) {
		if to == BreakerHalfOpen {
			panic("transition callback")
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	generation, err := b.start()
	if err != nil {
		t.Fatal(err)
	}
	b.complete(generation, true, false)
	b.mu.Lock()
	b.since = time.Now().Add(-b.cfg.OpenFor)
	b.mu.Unlock()
	func() {
		defer func() {
			if got := recover(); got != "transition callback" {
				t.Fatalf("callback panic = %v", got)
			}
		}()
		_, _ = b.start()
	}()
	generation, err = b.start()
	if err != nil {
		t.Fatalf("transition callback leaked the only half-open slot: %v", err)
	}
	b.complete(generation, false, false)
	if state := b.State(); state != BreakerClosed {
		t.Fatalf("state = %s", state)
	}
}

func TestBreakerSeparatesDownstreamTimeoutFromLocalCancellation(t *testing.T) {
	for _, tt := range []struct {
		name           string
		callerDeadline bool
		waitForGate    bool
		wantState      BreakerState
		wantSends      int
	}{
		{"managed deadline in transport", false, false, BreakerOpen, 1},
		{"caller deadline in transport", true, false, BreakerClosed, 1},
		{"managed deadline at gate", false, true, BreakerClosed, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, err := NewBreaker(BreakerConfig{ConsecutiveFailures: 1, OpenFor: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			cfg := hc.DefaultConfig()
			ctx := t.Context()
			var cancel context.CancelFunc
			if tt.callerDeadline {
				ctx, cancel = context.WithTimeout(ctx, 50*time.Millisecond)
				defer cancel()
			} else {
				cfg.Timeout = 50 * time.Millisecond
			}
			middlewares := []hc.AttemptMiddleware{WithBreaker(b)}
			if tt.waitForGate {
				middlewares = append(middlewares, WithGate(GateFunc(func(ctx context.Context, _ hc.AttemptInfo) (func(), error) {
					<-ctx.Done()
					return nil, ctx.Err()
				})))
			}
			var sends int
			c, err := hc.New(cfg, hc.WithAttemptMiddleware(middlewares...), hc.WithRoundTripper(stub(func(r *http.Request) (*http.Response, error) {
				sends++
				<-r.Context().Done()
				return nil, r.Context().Err()
			})))
			if err != nil {
				t.Fatal(err)
			}
			defer shutdownClient(t, c)
			r, err := c.NewRequest(ctx, http.MethodGet, "https://fixture.test")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = c.Do(r); !errors.Is(err, context.DeadlineExceeded) || b.State() != tt.wantState || sends != tt.wantSends {
				t.Fatalf("error = %v, breaker = %s, sends = %d", err, b.State(), sends)
			}
		})
	}
}

func TestBreakerSamplesToolkitAttemptsThroughHeaders(t *testing.T) {
	for _, tt := range []struct {
		name         string
		statuses     []int
		threshold    int
		bodyFails    bool
		wantErr      error
		wantSends    int
		wantState    BreakerState
		wantFailures int
	}{
		{"retry then success", []int{503, 503, 200}, 3, false, nil, 3, BreakerClosed, 2},
		{"all attempts fail", []int{503, 503, 503}, 4, false, hc.ErrRetryExhausted, 3, BreakerClosed, 3},
		{"open blocks next retry", []int{503, 503, 200}, 2, false, ErrCircuitOpen, 2, BreakerOpen, 0},
		{"body fails after successful headers", []int{200}, 1, true, io.ErrUnexpectedEOF, 1, BreakerClosed, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			breaker, err := NewBreaker(BreakerConfig{
				WindowSize: 4, MinSamples: tt.threshold, FailureRatio: 1, OpenFor: time.Minute,
			})
			if err != nil {
				t.Fatal(err)
			}
			cfg := hc.DefaultConfig()
			cfg.Retry.Enabled = true
			cfg.Retry.Delay = func(context.Context, hc.AttemptResult) (time.Duration, error) { return 0, nil }
			var sends int
			client, err := hc.New(cfg, hc.WithAttemptMiddleware(WithBreaker(breaker)), hc.WithRoundTripper(stub(func(*http.Request) (*http.Response, error) {
				if sends >= len(tt.statuses) {
					t.Fatalf("unexpected send %d", sends+1)
				}
				status := tt.statuses[sends]
				sends++
				var body io.Reader = strings.NewReader("complete")
				if tt.bodyFails {
					body = iotest.ErrReader(io.ErrUnexpectedEOF)
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(body)}, nil
			})))
			if err != nil {
				t.Fatal(err)
			}
			defer shutdownClient(t, client)
			req, err := client.NewRequest(t.Context(), http.MethodGet, "https://fixture.test")
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = client.DoText(req)
			if !errors.Is(err, tt.wantErr) || sends != tt.wantSends || breaker.State() != tt.wantState {
				t.Fatalf("error = %v, sends = %d, breaker = %v", err, sends, breaker.State())
			}
			if tt.wantState == BreakerClosed && (breaker.samples != tt.wantSends || breaker.failures != tt.wantFailures) {
				t.Fatalf("breaker observed %d samples with %d failures", breaker.samples, breaker.failures)
			}
		})
	}
}

func TestGateReleasesPermitWhenBeforeAttemptPanics(t *testing.T) {
	g, e := NewConcurrencyGate(ConcurrencyConfig{Limit: 1})
	if e != nil {
		t.Fatal(e)
	}
	c, e := hc.New(hc.DefaultConfig(), hc.WithAttemptMiddleware(WithGate(g)), hc.WithRoundTripper(stub(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("data"))}, nil
	})))
	if e != nil {
		t.Fatal(e)
	}
	defer shutdownClient(t, c)
	request := func() *http.Request {
		r, e := c.NewRequest(t.Context(), "GET", "https://fixture.test")
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = c.Stream(request(), hc.WithCallBeforeAttempt(func(*http.Request, hc.AttemptInfo) error { panic("hook boom") }))
	}()
	if recovered != "hook boom" {
		t.Fatalf("original panic must propagate, got %v", recovered)
	}
	if _, _, e := c.DoText(request()); e != nil {
		t.Fatalf("permit leaked after recovered panic: %v", e)
	}
}
