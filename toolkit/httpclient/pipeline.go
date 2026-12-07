package httpclient

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/httpclient/internal/attempt"
)

type attemptKey struct{}
type attemptState struct {
	number            int
	opts              callOptions
	base              shape
	entered           atomic.Bool
	sent, nativeError bool
	ctx               context.Context
	res               *http.Response
	err               error
	responseClosed    bool
}

// closeResponse keeps ownership with the attempt until execute either closes
// the native body or hands it to the caller's managed body. A response returned
// alongside a native redirect error has already been closed by net/http.
func (s *attemptState) closeResponse(res *http.Response) error {
	if res == nil || res.Body == nil {
		return nil
	}
	if res == s.res {
		if s.responseClosed || s.nativeError {
			return nil
		}
		s.responseClosed = true
	}
	return res.Body.Close()
}

type shape struct {
	method, target, host string
	length               int64
	body                 any
}

func requestShape(r *http.Request) shape {
	s := shape{method: r.Method, host: r.Host, length: r.ContentLength, body: r.Body}
	if r.URL != nil {
		s.target = r.URL.String()
	}
	return s
}
func unchanged(s shape, r *http.Request, query bool) bool {
	if r == nil || r.URL == nil {
		return false
	}
	next := requestShape(r)
	if query {
		old, _, _ := strings.Cut(s.target, "?")
		got, _, _ := strings.Cut(next.target, "?")
		s.target, next.target = old, got
	}
	return s.method == next.method && s.target == next.target && s.host == next.host && s.length == next.length && reflect.DeepEqual(s.body, next.body)
}

func (c *Client) beforeRequest(r *http.Request) error {
	s := requestShape(r)
	for _, h := range c.ext.before {
		if err := h(r); err != nil {
			return failure("before request", KindHook, err)
		}
		if !unchanged(s, r, false) {
			return failure("before request", KindPolicy, errTarget)
		}
		if _, err := normalizeHeaders(r.Header); err != nil {
			return failure("before request", KindPolicy, err)
		}
	}
	return nil
}

func (c *Client) sendAttempt(r *http.Request, a AttemptInfo) (res *http.Response, err error) {
	if r == nil {
		return nil, invalidConfig("middleware request")
	}
	s, ok := r.Context().Value(attemptKey{}).(*attemptState)
	if !ok || !s.entered.CompareAndSwap(false, true) {
		return nil, failure("middleware next", KindHook, errors.New("next requires the original attempt context and can be called only once"))
	}
	defer func() { s.err = err }()
	if !unchanged(s.base, r, false) || r.GetBody != nil {
		return nil, failure("middleware request", KindPolicy, errTarget)
	}
	if _, err := normalizeHeaders(r.Header); err != nil {
		return nil, failure("validate headers", KindPolicy, err)
	}
	for _, group := range [][]BeforeAttempt{c.ext.attempts, s.opts.before} {
		for _, h := range group {
			if err := h(r, a); err != nil {
				return nil, failure("before attempt", KindHook, err)
			}
			if !unchanged(s.base, r, false) || r.GetBody != nil {
				return nil, failure("before attempt", KindPolicy, errTarget)
			}
			if _, err := normalizeHeaders(r.Header); err != nil {
				return nil, failure("validate headers", KindPolicy, err)
			}
		}
	}
	if r.Header == nil {
		r.Header = make(http.Header)
	}
	if s.opts.keyName != "" {
		if c.cfg.Target.Mode == TargetPublicOnly && r.URL.Scheme != "https" {
			return nil, failure("idempotency key", KindPolicy, errTarget)
		}
		r.Header.Set(s.opts.keyName, s.opts.key)
	}
	if c.ext.auth != nil || c.ext.signer != nil {
		if r.URL.Scheme != "https" || len(c.ext.origins) != 0 && !slices.Contains(c.ext.origins, origin(r.URL)) {
			return nil, failure("credential target", KindPolicy, errTarget)
		}
	}
	if c.ext.auth != nil {
		if err := c.ext.auth.Authenticate(r, a); err != nil {
			return nil, failure("authenticate", KindAuth, err)
		}
		if !unchanged(s.base, r, true) || r.GetBody != nil {
			return nil, failure("authenticate", KindPolicy, errTarget)
		}
	}
	if err := c.checkAttemptHeaders(r, s.opts); err != nil {
		return nil, err
	}
	if c.ext.signer != nil {
		shape := requestShape(r)
		if err := c.ext.signer.Sign(r, a); err != nil {
			return nil, failure("sign request", KindAuth, err)
		}
		if !unchanged(shape, r, false) || r.GetBody != nil {
			return nil, failure("sign request", KindPolicy, errTarget)
		}
		if err := c.checkAttemptHeaders(r, s.opts); err != nil {
			return nil, err
		}
	}
	if err := c.validateRequest(r); err != nil {
		return nil, err
	}
	if err := contextError(s.ctx); err != nil {
		return nil, err
	}
	ctx, release := s.transportContext(r.Context())
	res, err = c.native.Do(r.WithContext(ctx))
	s.sent = true
	if err != nil {
		release()
	} else if res.StatusCode >= http.StatusOK {
		if body, ok := r.Body.(*requestBody); ok && body.stopUpload != nil {
			body.stopUpload()
		}
	}
	if errors.Is(context.Cause(s.ctx), attempt.ErrDeadline) && errors.Is(err, context.DeadlineExceeded) {
		err = errors.Join(err, attempt.ErrDownstreamTimeout)
	}
	s.res, s.nativeError = res, err != nil
	return res, err
}

func (c *Client) checkAttemptHeaders(r *http.Request, o callOptions) error {
	headers := r.Header.Clone()
	if o.keyName != "" {
		v, ok := headers[o.keyName]
		if !ok || len(v) != 1 || v[0] != o.key {
			return failure("validate headers", KindPolicy, ErrReservedHeader)
		}
		delete(headers, o.keyName)
	}
	h, err := normalizeHeaders(headers)
	if err != nil {
		return failure("validate headers", KindPolicy, err)
	}
	for key := range h {
		if c.cfg.Target.Mode == TargetPublicOnly && !publicHeader(key) || c.native.Jar != nil && key == "Cookie" ||
			sensitiveHeader(key) && (r.URL.Scheme != "https" || c.base == nil && !slices.Contains(c.ext.origins, origin(r.URL))) {
			return failure("validate headers", KindPolicy, errTarget)
		}
	}
	if o.keyName != "" {
		h.Set(o.keyName, o.key)
	}
	r.Header = h
	return nil
}

func attemptMeta(res *http.Response, m ResponseMeta, a AttemptInfo, i int, elapsed time.Duration, sent bool) ResponseMeta {
	m.Duration, m.Origin, m.StatusCode, m.Protocol, m.headers = elapsed, a.Origin, 0, "", nil
	if sent {
		m.Attempts = i
		m.RetryCount = i - 1
	}
	if res != nil {
		m.StatusCode, m.Protocol, m.headers = res.StatusCode, res.Proto, res.Header.Clone()
		if res.Request != nil && res.Request.URL != nil {
			m.Origin = origin(res.Request.URL)
		}
	}
	return m
}

func (c *Client) reportRetry(ctx context.Context, ev RetryEvent) {
	for _, h := range c.retryHooks {
		h(ctx, ev)
	}
	phase := ObserveRetryScheduled
	if ev.Phase == RetryStarted {
		phase = ObserveRetryStarted
	}
	c.emit(ctx, phase, ev.Previous.Meta, errorKind(ev.Previous.Err), 0)
}

func (c *Client) mapError(ctx context.Context, err error) error {
	if c.ext.mapper == nil {
		return err
	}
	if e, ok := errors.AsType[*Error](err); ok {
		if mapped := c.ext.mapper(ctx, e); mapped != nil && !errors.Is(err, mapped) {
			return responseFailure("map response error", e.Kind(), e.Meta(), errors.Join(err, mapped))
		}
	}
	return err
}

// linkedContext lets a middleware-derived context report the managed
// context's error and never a later deadline than the managed one.
type linkedContext struct {
	context.Context
	managed context.Context
}

func (l linkedContext) Err() error {
	if err := l.managed.Err(); err != nil {
		return err
	}
	return l.Context.Err()
}

func (l linkedContext) Deadline() (time.Time, bool) {
	own, ok := l.Context.Deadline()
	limit, bounded := l.managed.Deadline()
	if !bounded || ok && own.Before(limit) {
		return own, ok
	}
	return limit, true
}

// transportContext returns the context handed to the native transport. A
// middleware may derive from the managed context to add values or a tighter
// deadline. Those survive, but the result is always cancelled with the managed
// context and never reports a later deadline than it. The returned release
// func frees the link early when the transport fails; otherwise the link ends
// with the managed context, which outlives the response body.
func (s *attemptState) transportContext(derived context.Context) (context.Context, func()) {
	if derived == s.ctx || derived == nil {
		return s.ctx, func() {}
	}
	ctx, cancel := context.WithCancelCause(derived)
	stop := context.AfterFunc(s.ctx, func() { cancel(context.Cause(s.ctx)) })
	return linkedContext{ctx, s.ctx}, func() {
		stop()
		cancel(nil)
	}
}
