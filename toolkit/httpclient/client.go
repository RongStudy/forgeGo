package httpclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/httpclient/internal/attempt"
)

// Client is safe for concurrent use after New. Do not copy it after use.
type Client struct {
	cfg        Config
	base       *url.URL
	native     *http.Client
	owned      *http.Transport
	identity   bool
	life       context.Context
	cancelLife context.CancelFunc
	mu         sync.Mutex
	active     int
	closing    bool
	drained    chan struct{}
	owner      *Registry
	ext        extensions
	attempt    AttemptFunc
	retryHooks []RetryHook
}

// New checks cfg and builds a client without making network requests.
func New(cfg Config, opts ...Option) (*Client, error) {
	p, err := planClient(cfg, opts)
	if err != nil {
		return nil, err
	}
	p.cfg.DefaultHeaders = p.headers
	p.cfg.Target.AllowedOrigins = slices.Clone(cfg.Target.AllowedOrigins)
	p.cfg.Target.AllowedPorts = slices.Clone(cfg.Target.AllowedPorts)
	p.cfg.Target.DeniedCIDRs = slices.Clone(cfg.Target.DeniedCIDRs)
	p.cfg.Redirect.AllowedOrigins = slices.Clone(cfg.Redirect.AllowedOrigins)
	p.cfg.Transport.TLS.IdentityOrigins = slices.Clone(cfg.Transport.TLS.IdentityOrigins)
	p.cfg.Retry.Statuses = slices.Clone(p.cfg.Retry.Statuses)
	p.cfg.Logging.BodyJSONAllowPaths = slices.Clone(cfg.Logging.BodyJSONAllowPaths)
	p.cfg.Logging.RedactJSONPaths = slices.Clone(cfg.Logging.RedactJSONPaths)
	life, cancel := context.WithCancel(context.Background())
	rt, owned := makeTransport(p, life)
	c := &Client{cfg: p.cfg, base: p.base, owned: owned, life: life, cancelLife: cancel, drained: make(chan struct{}),
		identity: transportIdentity(cfg.Transport.TLS) || p.opts.template != nil && templateIdentity(p.opts.template)}
	c.ext = p.opts.extensions
	c.native = &http.Client{Transport: rt, CheckRedirect: c.checkRedirect, Jar: p.opts.jar}
	c.attempt = c.sendAttempt
	for i := len(c.ext.middleware) - 1; i >= 0; i-- {
		c.attempt = c.ext.middleware[i](c.attempt)
		if c.attempt == nil {
			c.terminate()
			return nil, invalidConfig("middleware result")
		}
	}
	c.retryHooks = p.opts.retryHooks
	return c, nil
}

// CloseIdleConnections closes only idle connections in this client's owned pool.
func (c *Client) CloseIdleConnections() {
	if c.owned != nil {
		c.owned.CloseIdleConnections()
	}
}

type nativeEscape struct{ c *Client }

func (r nativeEscape) RoundTrip(req *http.Request) (*http.Response, error) {
	if r.c.stopped() {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, ErrClientClosed
	}
	return r.c.native.Transport.RoundTrip(req)
}

// RoundTripper exposes borrowed native transport access. It bypasses Toolkit
// request policies and is unavailable for public-only clients.
func (c *Client) RoundTripper() (http.RoundTripper, error) {
	if c.cfg.Target.Mode == TargetPublicOnly {
		return nil, ErrNativeAccessDenied
	}
	if c.stopped() {
		return nil, ErrClientClosed
	}
	return nativeEscape{c}, nil
}

// UnsafeHTTPClient returns a new native client shell backed by the borrowed
// RoundTripper. Its requests bypass managed policies and in-flight tracking.
func (c *Client) UnsafeHTTPClient() (*http.Client, error) {
	rt, err := c.RoundTripper()
	if err != nil {
		return nil, err
	}
	return &http.Client{Transport: rt, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

func (c *Client) checkURL(u *url.URL, redirected bool) error {
	if checkTarget(c.cfg.Target, u) != nil ||
		(!redirected && c.base != nil && origin(c.base) != origin(u)) ||
		(len(c.cfg.Transport.TLS.IdentityOrigins) != 0 && !slices.Contains(c.cfg.Transport.TLS.IdentityOrigins, origin(u))) {
		return failure("validate target", KindPolicy, errTarget)
	}
	return nil
}

func hasBody(req *http.Request) bool { return req.Body != nil && req.Body != http.NoBody }

func (c *Client) checkRedirect(next *http.Request, via []*http.Request) error {
	first := via[0]
	r := c.cfg.Redirect
	if r.Mode == RedirectNone || len(via) > r.MaxHops || c.identity || c.ext.signer != nil || c.ext.auth != nil || first.Header.Get("Idempotency-Key") != "" || first.Header.Get("X-Idempotency-Key") != "" || hasBody(first) ||
		(first.Method != http.MethodGet && first.Method != http.MethodHead) {
		return http.ErrUseLastResponse
	}
	cross := origin(next.URL) != origin(first.URL)
	if cross && r.Mode == RedirectSameOrigin {
		return http.ErrUseLastResponse
	}
	if err := c.checkURL(next.URL, true); err != nil {
		return err
	}
	if cross {
		if next.URL.Scheme != "https" || !slices.Contains(r.AllowedOrigins, origin(next.URL)) || !slices.Contains(c.cfg.Target.AllowedOrigins, origin(next.URL)) {
			return failure("redirect", KindPolicy, errTarget)
		}
		for key := range first.Header {
			if sensitiveHeader(key) {
				return http.ErrUseLastResponse
			}
		}
		for key := range next.Header {
			if !publicHeader(key) || key == "Last-Event-Id" {
				delete(next.Header, key)
			}
		}
		next.URL.RawQuery = ""
		next.URL.ForceQuery = false
	}
	next.Header.Del("Referer")
	return nil
}

// Do returns a native response and a caller-owned bounded body, regardless of
// status. On a redirect policy error it may also return an already-closed response.
func (c *Client) Do(req *http.Request, opts ...CallOption) (*http.Response, error) {
	res, _, _, err := c.execute(req, false, false, opts)
	return res, err
}

// Stream has Do's status and ownership semantics with the stream time/byte budget.
func (c *Client) Stream(req *http.Request, opts ...CallOption) (*http.Response, error) {
	res, _, _, err := c.execute(req, true, false, opts)
	return res, err
}

func (c *Client) execute(req *http.Request, stream, consume bool, opts []CallOption) (res *http.Response, meta ResponseMeta, limit int64, err error) {
	if req == nil {
		return nil, meta, 0, invalidConfig("request")
	}
	if hasBody(req) && nilValue(req.Body) {
		return nil, meta, 0, invalidConfig("request body")
	}
	// Take ownership even when validation fails before sending.
	var input *onceBody
	if hasBody(req) {
		input = &onceBody{ReadCloser: req.Body}
	}
	var activeAttempt *attemptState
	var finishEarly func()
	defer func() {
		if finishEarly != nil {
			defer finishEarly()
		}
		if activeAttempt != nil {
			// On abnormal exits (including a panic in middleware or a header hook),
			// res might not yet be assigned even though the transport returned it.
			_ = activeAttempt.closeResponse(activeAttempt.res)
		}
		if input != nil && (activeAttempt == nil || !activeAttempt.sent) {
			if closeErr := input.Close(); closeErr != nil {
				err = failure("close request body", classify(err, KindBodyRead), errors.Join(err, closeErr))
			}
		}
	}()
	if !c.admit() {
		return nil, meta, 0, ErrClientClosed
	}
	finishEarly = c.release
	var o callOptions
	for _, opt := range opts {
		if opt.apply == nil {
			return nil, meta, 0, invalidConfig("call option")
		}
		if reject := opt.apply(&o); reject != nil {
			return nil, meta, 0, reject
		}
	}
	started := time.Now()
	limit = c.cfg.Limits.MaxResponseBodyBytes
	timeout, idle := c.cfg.Timeout, time.Duration(0)
	if stream {
		limit, timeout, idle = c.cfg.Limits.MaxStreamBodyBytes, c.cfg.StreamTimeout, c.cfg.StreamIdleTimeout
	}
	if o.responseMode == 1 {
		limit, timeout, idle = c.cfg.Limits.MaxDownloadBodyBytes, c.cfg.StreamTimeout, c.cfg.StreamIdleTimeout
	}
	if o.idle > 0 && idle > 0 {
		idle = min(o.idle, idle)
	}
	if o.limit != 0 {
		limit = min(limit, o.limit)
	}
	if o.timeout != 0 && (timeout == 0 || o.timeout < timeout) {
		timeout = o.timeout
	}
	ctx, cancel := context.WithCancelCause(req.Context())
	drop := func() {}
	if timeout != 0 {
		ctx, drop = context.WithTimeoutCause(ctx, timeout, attempt.ErrDeadline)
	}
	stop := context.AfterFunc(c.life, func() { cancel(ErrClientClosed) })
	if c.life.Err() != nil {
		cancel(ErrClientClosed)
	}
	finish := sync.OnceFunc(func() { stop(); drop(); cancel(nil); c.release() })
	var began bool
	finishEarly = func() {
		defer finish()
		if began {
			m := meta
			m.Duration = time.Since(started)
			c.emit(ctx, ObserveCallDone, m, errorKind(err), 0)
		}
	}
	defer func() {
		if err != nil {
			err = c.mapError(ctx, err)
		}
	}()
	if check := c.validateRequest(req); check != nil {
		return nil, meta, limit, check
	}
	if e := contextError(ctx); e != nil {
		return nil, meta, limit, failure("send request", classify(e, KindTransport), e)
	}
	headers, e := normalizeHeaders(req.Header)
	if e != nil {
		return nil, meta, limit, failure("validate headers", KindPolicy, e)
	}
	out := req.Clone(ctx)
	if out.Method == "" {
		out.Method = http.MethodGet
	}
	out.Header = c.cfg.DefaultHeaders.Clone()
	for key, values := range headers {
		if len(values) == 0 {
			delete(out.Header, key)
			continue
		}
		out.Header[key] = values
	}
	meta = ResponseMeta{Method: out.Method, Origin: origin(out.URL), Route: o.route}
	began = true
	c.emit(ctx, ObserveCallStart, meta, "", 0)
	if e := c.beforeRequest(out); e != nil {
		return nil, meta, limit, e
	}
	policy := c.cfg.Retry
	if o.retry != nil {
		policy = *o.retry
	}
	summaries := make([]AttemptSummary, 0, policy.MaxAttempts)
	exhausted := false
	for i := 1; ; i++ {
		if i > 1 && hasBody(req) {
			body, openErr := req.GetBody()
			if openErr != nil || nilValue(body) {
				if !nilValue(body) {
					openErr = errors.Join(openErr, body.Close())
				}
				if openErr == nil {
					openErr = errors.New("missing replay body")
				}
				return nil, meta, limit, responseFailure("open retry body", KindBodyRead, meta, openErr)
			}
			input = &onceBody{ReadCloser: body}
			activeAttempt = nil
		}
		attempt := out.Clone(ctx)
		attempt.GetBody = nil
		var body *requestBody
		if input != nil {
			body = &requestBody{input: input, bounded: boundedReader{r: input, left: c.cfg.Limits.MaxRequestBodyBytes, tooLarge: ErrRequestTooLarge}}
			attempt.Body = body
		}
		a := AttemptInfo{Number: i, Method: attempt.Method, Origin: origin(attempt.URL)}
		state := &attemptState{opts: o, base: requestShape(attempt), number: i}
		activeAttempt = state
		attempt = attempt.WithContext(context.WithValue(ctx, attemptKey{}, state))
		state.ctx = attempt.Context()
		if input != nil {
			if lazy, ok := input.ReadCloser.(*lazyBody); ok {
				lazy.ctx = state.ctx
				if lazy.multipart {
					writeCtx, finishWrite := context.WithCancel(state.ctx)
					body.writeDone, body.finishWrite = writeCtx.Done(), finishWrite
					body.uploadCtx, body.stopUpload = context.WithCancel(state.ctx)
					lazy.ctx = context.WithValue(state.ctx, uploadContextKey{}, body.uploadCtx)
				}
			}
		}
		c.emit(ctx, ObserveAttemptStart, ResponseMeta{Attempts: i, Method: a.Method, Origin: a.Origin, Route: o.route}, "", 0)
		res, e = c.attempt(attempt, a)
		if state.entered.CompareAndSwap(false, true) && e == nil {
			e = failure("middleware", KindHook, errors.New("middleware did not send request"))
		}
		if e == nil && res == nil {
			e = failure("middleware", KindHook, errors.New("middleware discarded the response"))
		}
		if e == nil && res != state.res {
			e = failure("middleware", KindHook, errors.New("middleware must return the native response"))
		}
		if e != nil && state.err == nil {
			e = failure("middleware", KindHook, e)
		}
		if e != nil && state.res != nil && res != state.res && !state.nativeError {
			_ = state.closeResponse(state.res)
		}
		if !state.nativeError && e != nil && res != nil {
			_ = state.closeResponse(res)
			res = nil
		}
		meta = attemptMeta(res, meta, a, i, time.Since(started), state.sent)
		if e == nil && res != nil {
			for _, h := range c.ext.headers {
				if hookErr := h(ctx, AttemptResult{a, meta, nil}); hookErr != nil {
					e = failure("after response headers", KindHook, errors.Join(hookErr, state.closeResponse(res)))
					res = nil
					break
				}
			}
		}
		summaries = append(summaries, AttemptSummary{Number: i, StatusCode: meta.StatusCode, Kind: errorKind(e), Elapsed: meta.Duration})
		c.emit(ctx, ObserveAttemptHeaders, meta, errorKind(e), 0)
		result := AttemptResult{a, meta, e}
		if !state.sent || !retryable(policy, ctx, result, req, o.keyName != "") {
			break
		}
		if i >= policy.MaxAttempts {
			exhausted = true
			break
		}
		d, delayErr := retryDelay(policy, ctx, result)
		if errors.Is(delayErr, ErrRetryExhausted) {
			exhausted = true
			break
		}
		if delayErr != nil {
			if res != nil {
				delayErr = errors.Join(delayErr, state.closeResponse(res))
			}
			return nil, meta, limit, responseFailure("retry delay", KindHook, meta, errors.Join(e, delayErr))
		}
		if res != nil {
			_ = state.closeResponse(res)
			res = nil
		}
		if body != nil {
			if closeErr := body.Close(); closeErr != nil {
				return nil, meta, limit, responseFailure("close retry body", KindBodyRead, meta, closeErr)
			}
		}
		c.reportRetry(ctx, RetryEvent{RetryScheduled, result, i + 1, d})
		timer := time.NewTimer(d)
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
		if canceled := contextError(ctx); canceled != nil {
			meta.summaries = summaries
			return nil, meta, limit, responseFailure("wait for retry", classify(canceled, KindCanceled), meta, errors.Join(canceled, e))
		}
		c.reportRetry(ctx, RetryEvent{RetryStarted, result, i + 1, d})
	}
	meta.summaries, meta.exhausted = summaries, exhausted
	if e != nil {
		meta.transientBeforeHeaders = activeAttempt.nativeError && activeAttempt.res == nil && transientNetworkError(activeAttempt.err)
		e = errors.Join(e, contextError(ctx))
		var final error = responseFailure("send request", classify(e, KindTransport), meta, e)
		if exhausted {
			final = newRetryError(final, summaries)
		}
		return res, meta, limit, final
	}
	if e := contextError(ctx); e != nil {
		return nil, meta, limit, responseFailure("receive response", classify(e, KindBodyRead), meta, errors.Join(e, activeAttempt.closeResponse(res)))
	}
	success := res.StatusCode >= 200 && res.StatusCode < 300
	if o.responseMode != 0 {
		success = res.StatusCode == http.StatusOK
	}
	if responseHasBody(out, res) && success && res.ContentLength > limit {
		e := errors.Join(ErrResponseTooLarge, activeAttempt.closeResponse(res))
		return nil, meta, limit, responseFailure("read response", KindLimit, meta, e)
	}
	if !responseHasBody(out, res) {
		if closeErr := activeAttempt.closeResponse(res); closeErr != nil {
			return nil, meta, limit, responseFailure("close empty response", KindBodyRead, meta, closeErr)
		}
		res.Body = http.NoBody
		if !consume {
			return res, meta, limit, nil
		}
	}
	finalMeta := meta
	res.Body = newResponseBody(res.Body, ctx, cancel, finish, limit, idle, meta, consume, func(bodyErr error, n int64) {
		m := finalMeta
		m.Duration = time.Since(started)
		c.emit(ctx, ObserveBodyDone, m, errorKind(bodyErr), n)
		c.emit(ctx, ObserveCallDone, m, errorKind(bodyErr), n)
	})
	activeAttempt.responseClosed = true // the managed body now owns the response
	finishEarly = nil
	return res, meta, limit, nil
}

func (c *Client) validateRequest(req *http.Request) error {
	if req.Method != "" && !token(req.Method) || strings.EqualFold(req.Method, http.MethodConnect) || req.RequestURI != "" {
		return invalidConfig("request method or request URI")
	}
	if err := c.checkURL(req.URL, false); err != nil {
		return err
	}
	if req.Host != "" && req.Host != req.URL.Host || len(req.Trailer) != 0 || len(req.TransferEncoding) != 0 {
		return failure("validate request", KindPolicy, errTarget)
	}
	if hasBody(req) && req.ContentLength > c.cfg.Limits.MaxRequestBodyBytes {
		return failure("validate request", KindLimit, ErrRequestTooLarge)
	}
	return nil
}

func responseHasBody(req *http.Request, res *http.Response) bool {
	return req.Method != http.MethodHead && res.StatusCode != http.StatusNoContent && res.StatusCode != http.StatusResetContent &&
		res.StatusCode != http.StatusNotModified && res.Body != http.NoBody
}

func contextError(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	return errors.Join(ctx.Err(), context.Cause(ctx))
}

func responseFailure(op string, kind ErrorKind, m ResponseMeta, cause error) *Error {
	e := failure(op, kind, cause)
	e.meta = m
	return e
}

type requestBody struct {
	input       io.Closer
	bounded     boundedReader
	uploadCtx   context.Context
	stopUpload  context.CancelFunc
	writeDone   <-chan struct{}
	finishWrite context.CancelFunc
}

func (r *requestBody) Read(p []byte) (int, error) {
	n, err := r.bounded.Read(p)
	if err == io.EOF { //nolint:errorlint // io.Reader end-of-input is bare EOF; wrapped source errors must propagate.
		return n, io.EOF
	}
	if err != nil {
		if r.uploadCtx != nil && r.uploadCtx.Err() != nil {
			// A write error can close an HTTP/1 connection even after final
			// headers. Wait until the response ends or the transport closes
			// the request body. This also covers failures during lazy opening.
			<-r.writeDone
		}
		err = failure("read request body", classify(err, KindBodyRead), err)
	}
	return n, err
}

func (r *requestBody) Close() error {
	if r.stopUpload != nil {
		r.finishWrite()
		defer r.stopUpload()
	}
	return r.input.Close()
}
