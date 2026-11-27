package httpclient

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"
)

type dialFunc func(context.Context, string, string) (net.Conn, error)
type proxyFunc func(*http.Request) (*url.URL, error)

// Option configures a Client before it is published. Its zero value is invalid.
type Option struct{ apply func(*clientOptions) error }

type clientOptions struct {
	template   *http.Transport
	borrowed   http.RoundTripper
	dial       dialFunc
	resolver   *net.Resolver
	proxy      proxyFunc
	retry      *RetryPolicy
	retryHooks []RetryHook
	jar        http.CookieJar
	extensions
}

// WithTransport clones a template into a fresh, owned pool.
func WithTransport(template *http.Transport) Option {
	return Option{func(o *clientOptions) error {
		if template == nil || o.template != nil || o.borrowed != nil {
			return invalidConfig("transport source")
		}
		o.template = template
		return nil
	}}
}

// WithRoundTripper borrows an immutable, concurrency-safe transport without closing it.
func WithRoundTripper(rt http.RoundTripper) Option {
	return Option{func(o *clientOptions) error {
		if nilValue(rt) || o.template != nil || o.borrowed != nil {
			return invalidConfig("transport source")
		}
		o.borrowed = rt
		return nil
	}}
}

// WithDialContext sets the dialer of an owned trusted transport.
func WithDialContext(dial func(context.Context, string, string) (net.Conn, error)) Option {
	return Option{func(o *clientOptions) error {
		if dial == nil || o.dial != nil {
			return invalidConfig("transport dialer")
		}
		o.dial = dial
		return nil
	}}
}

// WithResolver sets the resolver of an owned trusted transport. Do not mutate it after registration.
func WithResolver(resolver *net.Resolver) Option {
	return Option{func(o *clientOptions) error {
		if resolver == nil || o.resolver != nil {
			return invalidConfig("transport resolver")
		}
		o.resolver = resolver
		return nil
	}}
}

// WithProxyFunc sets a trusted proxy function instead of static or environment proxy settings.
func WithProxyFunc(proxy func(*http.Request) (*url.URL, error)) Option {
	return Option{func(o *clientOptions) error {
		if proxy == nil || o.proxy != nil {
			return invalidConfig("transport proxy callback")
		}
		o.proxy = proxy
		return nil
	}}
}

func nilValue(v any) bool {
	if v == nil {
		return true
	}
	r := reflect.ValueOf(v)
	switch r.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return r.IsNil()
	}
	return false
}

// CallOption overrides a setting for one operation. Its zero value is invalid.
type CallOption struct{ apply func(*callOptions) error }

type callOptions struct {
	timeout      time.Duration
	limit        int64
	route        string
	hasRoute     bool
	retry        *RetryPolicy
	keyName, key string
	before       []BeforeAttempt
	responseMode uint8
	idle         time.Duration
}

// WithTimeout supplies a positive ceiling without extending an existing deadline.
func WithTimeout(timeout time.Duration) CallOption {
	return CallOption{func(o *callOptions) error {
		if timeout <= 0 || o.timeout != 0 {
			return invalidConfig("call timeout")
		}
		o.timeout = timeout
		return nil
	}}
}

// WithResponseLimit supplies a positive ceiling without increasing the client limit.
func WithResponseLimit(maxBytes int64) CallOption {
	return CallOption{func(o *callOptions) error {
		if maxBytes <= 0 || o.limit != 0 {
			return invalidConfig("call response limit")
		}
		o.limit = maxBytes
		return nil
	}}
}

// WithRoute attaches a low-cardinality application label. Do not use user input.
func WithRoute(label string) CallOption {
	return CallOption{func(o *callOptions) error {
		if o.hasRoute || len(label) > 128 || strings.IndexFunc(label, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_')
		}) >= 0 {
			return invalidConfig("call route")
		}
		o.route, o.hasRoute = label, true
		return nil
	}}
}
