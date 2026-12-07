package httpclient

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/logcontext"
)

// TokenFunc obtains a credential for the current attempt and must be concurrency-safe.
type TokenFunc func(context.Context) (string, error)

// Authenticator sets credential headers or query keys without changing the destination.
type Authenticator interface {
	Authenticate(*http.Request, AttemptInfo) error
}

// AuthenticatorFunc adapts a callback to Authenticator.
type AuthenticatorFunc func(*http.Request, AttemptInfo) error

func (f AuthenticatorFunc) Authenticate(r *http.Request, a AttemptInfo) error { return f(r, a) }

// Signer adds a signature after authentication and cannot consume the request body.
type Signer interface {
	Sign(*http.Request, AttemptInfo) error
}

// SignerFunc adapts a callback to Signer.
type SignerFunc func(*http.Request, AttemptInfo) error

func (f SignerFunc) Sign(r *http.Request, a AttemptInfo) error { return f(r, a) }

// Bearer sets the Authorization header using the current token.
func Bearer(source TokenFunc) Authenticator {
	return HeaderAPIKey("Authorization", func(ctx context.Context) (string, error) {
		if source == nil {
			return "", errors.New("missing token source")
		}
		v, e := source(ctx)
		if v == "" && e == nil {
			e = errors.New("empty bearer token")
		}
		return "Bearer " + v, e
	})
}

// Basic sets RFC 7617 credentials on a credential-scoped HTTPS request.
func Basic(username, password string) Authenticator {
	return AuthenticatorFunc(func(r *http.Request, _ AttemptInfo) error {
		if username == "" || strings.Contains(username, ":") || strings.IndexFunc(username+password, control) >= 0 {
			return errors.New("invalid basic credentials")
		}
		r.SetBasicAuth(username, password)
		return nil
	})
}

// HeaderAPIKey sets a key in an application-defined request header.
func HeaderAPIKey(name string, source TokenFunc) Authenticator {
	return AuthenticatorFunc(func(r *http.Request, _ AttemptInfo) error {
		if !token(name) || reservedHeader(name) || source == nil {
			return errors.New("invalid API key binding")
		}
		v, e := source(r.Context())
		if e != nil {
			return e
		}
		if v == "" || strings.IndexFunc(v, control) >= 0 {
			return errors.New("invalid API key")
		}
		r.Header.Set(name, v)
		return nil
	})
}

// QueryAPIKey sets a key in the query. Prefer a header if the upstream allows it.
func QueryAPIKey(name string, source TokenFunc) Authenticator {
	return AuthenticatorFunc(func(r *http.Request, _ AttemptInfo) error {
		if name == "" || strings.IndexFunc(name, control) >= 0 || source == nil {
			return errors.New("invalid API key binding")
		}
		v, e := source(r.Context())
		if e != nil {
			return e
		}
		if v == "" || strings.IndexFunc(v, control) >= 0 {
			return errors.New("invalid API key")
		}
		q, e := url.ParseQuery(r.URL.RawQuery)
		if e != nil {
			return e
		}
		q.Set(name, v)
		r.URL.RawQuery = q.Encode()
		return nil
	})
}

// BeforeRequest can add headers or stop one logical operation before attempts.
type BeforeRequest func(*http.Request) error

// BeforeAttempt can add headers or reject one attempt before credentials are set.
type BeforeAttempt func(*http.Request, AttemptInfo) error

// AfterHeaders validates an attempt without access to its response body.
type AfterHeaders func(context.Context, AttemptResult) error

// BeforeDecode checks metadata before a nonempty success is decoded.
type BeforeDecode func(context.Context, ResponseMeta) error

// ErrorMapper adds a domain error to the final chain without replacing the cause.
type ErrorMapper func(context.Context, *Error) error

// AttemptFunc sends an attempt. The request and its context belong to the call.
type AttemptFunc func(*http.Request, AttemptInfo) (*http.Response, error)

// AttemptMiddleware wraps a send. Invoke next synchronously at most once, do not
// take ownership of request bodies, and return the original response if successful.
type AttemptMiddleware func(AttemptFunc) AttemptFunc

// LogFunc receives redacted structured log attributes.
type LogFunc func(context.Context, slog.Level, string, ...slog.Attr)

// Redactor returns false to omit an already-sanitized field.
type Redactor func(context.Context, string) bool

// ObservationPhase identifies a stage in one managed operation.
type ObservationPhase string

const (
	ObserveCallStart      ObservationPhase = "call_start"
	ObserveAttemptStart   ObservationPhase = "attempt_start"
	ObserveAttemptHeaders ObservationPhase = "attempt_headers"
	ObserveRetryScheduled ObservationPhase = "retry_scheduled"
	ObserveRetryStarted   ObservationPhase = "retry_started"
	ObserveBodyDone       ObservationPhase = "body_done"
	ObserveCallDone       ObservationPhase = "call_done"
)

// Observation contains body-free information suitable for instrumentation.
type Observation struct {
	Phase                 ObservationPhase
	Method, Origin, Route string
	StatusCode, Attempt   int
	Kind                  ErrorKind
	Elapsed               time.Duration
	Bytes                 int64
}

// Observer receives call events, including completion on internal cancellation
// goroutines. It must be safe under concurrent calls and must return without panicking.
type Observer func(context.Context, Observation)

// LoggingConfig controls metadata and opt-in allowlisted JSON log fields.
type LoggingConfig struct {
	Enabled, LogRequest, LogResponse, LogBody bool
	MaxBodyLogBytes                           int64

	// Deprecated: Request and response headers are omitted from logs.
	// This field has no effect.
	RedactHeaders []string
	// Deprecated: URL queries are omitted from logs. This field has no effect.
	RedactQuery []string

	RedactJSONPaths, BodyJSONAllowPaths []string
}

func defaultLogging() LoggingConfig {
	return LoggingConfig{LogRequest: true, LogResponse: true, MaxBodyLogBytes: 2048}
}

type extensions struct {
	auth       Authenticator
	signer     Signer
	origins    []string
	hasOrigins bool
	before     []BeforeRequest
	attempts   []BeforeAttempt
	headers    []AfterHeaders
	decode     []BeforeDecode
	middleware []AttemptMiddleware
	mapper     ErrorMapper
	log        LogFunc
	observers  []Observer
	redactor   Redactor
}

func register[T any](v T, field func(*clientOptions) *[]T) Option {
	return Option{func(o *clientOptions) error {
		if nilValue(v) {
			return invalidConfig("extension")
		}
		dst := field(o)
		*dst = append(*dst, v)
		return nil
	}}
}
func singleton[T any](v T, field func(*clientOptions) *T) Option {
	return Option{func(o *clientOptions) error {
		dst := field(o)
		if nilValue(v) || !nilValue(*dst) {
			return invalidConfig("extension")
		}
		*dst = v
		return nil
	}}
}

// WithAuthenticator registers the client's authenticator.
func WithAuthenticator(a Authenticator) Option {
	return singleton(a, func(o *clientOptions) *Authenticator { return &o.auth })
}

// WithSigner registers the client's last pre-send identity hook.
func WithSigner(s Signer) Option {
	return singleton(s, func(o *clientOptions) *Signer { return &o.signer })
}

// WithCookieJar borrows an independent jar for a dedicated HTTPS origin.
func WithCookieJar(jar http.CookieJar) Option {
	return singleton(jar, func(o *clientOptions) *http.CookieJar { return &o.jar })
}

// WithCredentialOrigins binds injected credentials to explicit HTTPS origins.
func WithCredentialOrigins(origins ...string) Option {
	origins = slices.Clone(origins)
	return Option{func(o *clientOptions) error {
		if o.hasOrigins || len(origins) == 0 || validateOrigins(origins, true) != nil {
			return invalidConfig("credential origins")
		}
		o.hasOrigins = true
		o.origins = origins
		return nil
	}}
}

// WithBeforeRequest appends a once-per-operation hook.
func WithBeforeRequest(h BeforeRequest) Option {
	return register(h, func(o *clientOptions) *[]BeforeRequest { return &o.before })
}

// WithBeforeAttempt appends a client-wide pre-attempt hook.
func WithBeforeAttempt(h BeforeAttempt) Option {
	return register(h, func(o *clientOptions) *[]BeforeAttempt { return &o.attempts })
}

// WithCallBeforeAttempt appends an operation hook after the client's hooks.
func WithCallBeforeAttempt(h BeforeAttempt) CallOption {
	return CallOption{func(o *callOptions) error {
		if h == nil {
			return invalidConfig("attempt hook")
		}
		o.before = append(o.before, h)
		return nil
	}}
}

// WithAfterHeaders appends a header-only response check.
func WithAfterHeaders(h AfterHeaders) Option {
	return register(h, func(o *clientOptions) *[]AfterHeaders { return &o.headers })
}

// WithBeforeDecode appends a check for successful, nonempty decode operations.
func WithBeforeDecode(h BeforeDecode) Option {
	return register(h, func(o *clientOptions) *[]BeforeDecode { return &o.decode })
}

// WithAttemptMiddleware installs wrappers in outer-to-inner order.
func WithAttemptMiddleware(m ...AttemptMiddleware) Option {
	m = slices.Clone(m)
	return Option{func(o *clientOptions) error {
		for _, v := range m {
			if v == nil {
				return invalidConfig("middleware")
			}
			o.middleware = append(o.middleware, v)
		}
		return nil
	}}
}

// WithErrorMapper installs a mapper for final synchronous errors.
func WithErrorMapper(m ErrorMapper) Option {
	return singleton(m, func(o *clientOptions) *ErrorMapper { return &o.mapper })
}

// WithLogFunc injects a logger without allocating or managing an output sink.
func WithLogFunc(log LogFunc) Option {
	return singleton(log, func(o *clientOptions) *LogFunc { return &o.log })
}

// WithObserver appends an observer on the managed pipeline.
func WithObserver(obs Observer) Option {
	return register(obs, func(o *clientOptions) *[]Observer { return &o.observers })
}

// WithRedactor installs stricter filtering for already-safe observations and logs.
func WithRedactor(r Redactor) Option {
	return singleton(r, func(o *clientOptions) *Redactor { return &o.redactor })
}

func validateExtensions(cfg Config) error {
	if cfg.Logging.MaxBodyLogBytes <= 0 || cfg.Logging.MaxBodyLogBytes > 1<<20 {
		return invalidConfig("logging body limit")
	}
	for _, list := range [][]string{cfg.Logging.RedactJSONPaths, cfg.Logging.BodyJSONAllowPaths} {
		for _, path := range list {
			if !strings.HasPrefix(path, "$.") || len(path) > 256 {
				return invalidConfig("logging JSON paths")
			}
			for part := range strings.SplitSeq(path[2:], ".") {
				if !token(part) || strings.ContainsAny(part, "*[]") {
					return invalidConfig("logging JSON paths")
				}
			}
		}
	}
	return nil
}

func validateIdentity(p clientPlan) error {
	o, cfg := p.opts, p.cfg
	if o.jar != nil && (p.base == nil || p.base.Scheme != "https" || !cfg.Target.RequireHTTPS || cfg.Redirect.Mode == RedirectAllowlist || o.signer != nil) {
		return invalidConfig("cookie jar scope")
	}
	if (o.auth != nil || o.signer != nil) && (!cfg.Target.RequireHTTPS || p.base == nil && !o.hasOrigins || p.base != nil && o.hasOrigins && !slices.Contains(o.origins, origin(p.base))) {
		return invalidConfig("credential scope")
	}
	if cfg.Target.Mode == TargetPublicOnly && (o.auth != nil || o.signer != nil || o.jar != nil || o.hasOrigins) {
		return invalidConfig("public-only credentials")
	}
	return nil
}

func (c *Client) emit(ctx context.Context, phase ObservationPhase, m ResponseMeta, kind ErrorKind, n int64) {
	o := Observation{phase, m.Method, m.Origin, m.Route, m.StatusCode, m.Attempts, kind, m.Duration, n}
	if f := c.ext.redactor; f != nil {
		if !f(ctx, "route") {
			o.Route = ""
		}
		if !f(ctx, "origin") {
			o.Origin = ""
		}
		if !f(ctx, "method") {
			o.Method = ""
		}
		if !f(ctx, "status") {
			o.StatusCode = 0
		}
	}
	if c.cfg.Target.Mode == TargetPublicOnly {
		o.Origin = ""
	}
	for _, obs := range c.ext.observers {
		obs(ctx, o)
	}
	log := c.cfg.Logging
	if c.ext.log == nil || !log.Enabled || !(phase == ObserveCallStart && log.LogRequest || phase == ObserveCallDone && log.LogResponse) {
		return
	}
	a := []slog.Attr{slog.String("method", o.Method), slog.String("origin", o.Origin), slog.String("route", o.Route), slog.Int("status", o.StatusCode), slog.Int("attempts", o.Attempt), slog.Duration("duration", o.Elapsed), slog.String("error_kind", string(o.Kind))}
	if id := logcontext.From(ctx); id.Trace != "" && c.cfg.Target.Mode != TargetPublicOnly && (c.ext.redactor == nil || c.ext.redactor(ctx, "trace_id")) {
		a = append(a, slog.String("trace_id", id.Trace))
	}
	c.ext.log(ctx, slog.LevelDebug, "outbound HTTP "+string(phase), a...)
}

// Only emit scalar fields explicitly selected from complete already-buffered JSON.
func (c *Client) logJSON(ctx context.Context, data []byte) {
	l := c.cfg.Logging
	if c.ext.log == nil || !l.Enabled || !l.LogBody || c.cfg.Target.Mode == TargetPublicOnly || len(data) == 0 || int64(len(data)) > l.MaxBodyLogBytes || len(l.BodyJSONAllowPaths) == 0 {
		return
	}
	var obj map[string]any
	if json.Unmarshal(data, &obj) != nil {
		return
	}
	a := []slog.Attr{}
	for _, path := range l.BodyJSONAllowPaths {
		if slices.ContainsFunc(l.RedactJSONPaths, func(parent string) bool { return strings.HasPrefix(path, parent+".") }) {
			continue
		}
		if !strings.HasPrefix(path, "$.") || slices.Contains(l.RedactJSONPaths, path) || (c.ext.redactor != nil && !c.ext.redactor(ctx, path)) {
			continue
		}
		var v any = obj
		valid := true
		for key := range strings.SplitSeq(path[2:], ".") {
			m, ok := v.(map[string]any)
			low := strings.ToLower(key)
			if !ok || sensitiveHeader(key) || strings.Contains(low, "password") || strings.Contains(low, "token") || strings.Contains(low, "secret") || strings.Contains(low, "key") {
				valid = false
				break
			}
			v = m[key]
		}
		if valid {
			switch v.(type) {
			case string, bool, float64:
				a = append(a, slog.Any(path, v))
			}
		}
	}
	if len(a) != 0 {
		c.ext.log(ctx, slog.LevelDebug, "outbound HTTP JSON fields", a...)
	}
}
