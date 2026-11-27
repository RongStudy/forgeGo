package httpclient

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"time"
)

// Config is an explicit snapshot. Construct it with DefaultConfig before overriding fields.
type Config struct {
	BaseURL           string
	Timeout           time.Duration
	StreamTimeout     time.Duration
	StreamIdleTimeout time.Duration
	DefaultHeaders    http.Header
	Transport         TransportConfig
	Limits            Limits
	Retry             RetryPolicy
	Logging           LoggingConfig
	Redirect          RedirectPolicy
	Target            TargetPolicy
}

// TransportConfig applies only to a Toolkit-created standard transport.
type TransportConfig struct {
	DialTimeout, TCPKeepAlive, IdleConnTimeout                        time.Duration
	TLSHandshakeTimeout, ResponseHeaderTimeout, ExpectContinueTimeout time.Duration
	MaxIdleConns, MaxIdleConnsPerHost, MaxConnsPerHost                int
	MaxResponseHeaderBytes                                            int64
	HTTP2                                                             bool
	Compression                                                       CompressionMode
	Proxy                                                             ProxyConfig
	TLS                                                               TLSConfig
}

// CompressionMode selects the standard transport's gzip behavior.
type CompressionMode string

const (
	CompressionAutoGzip CompressionMode = "auto_gzip"
	CompressionIdentity CompressionMode = "identity"
)

// ProxyMode determines where proxy routing is configured.
type ProxyMode string

const (
	ProxyDirect      ProxyMode = "direct"
	ProxyEnvironment ProxyMode = "environment"
	ProxyFixed       ProxyMode = "fixed"
)

// ProxyConfig selects direct, environment, or fixed proxy routing.
type ProxyConfig struct {
	Mode ProxyMode
	URL  string
}

// TLSConfig configures trust roots and optional client identity. Private keys
// and parsed certificate leaves supplied by callers must remain immutable.
type TLSConfig struct {
	MinVersion      uint16
	RootCAs         *x509.CertPool
	Certificates    []tls.Certificate
	ServerName      string
	IdentityOrigins []string
}

// Limits sets maximum body sizes in bytes, apart from MaxMultipartParts.
// Download and multipart fields are reserved for the corresponding helpers.
type Limits struct {
	MaxRequestBodyBytes, MaxResponseBodyBytes, MaxStreamBodyBytes int64
	MaxDownloadBodyBytes, MaxErrorPreviewBytes                    int64
	MaxMultipartParts                                             int
	MaxMultipartMetadataBytes                                     int64
}

// RedirectMode controls whether the managed client follows redirects.
type RedirectMode string

const (
	RedirectNone       RedirectMode = "none"
	RedirectSameOrigin RedirectMode = "same_origin"
	RedirectAllowlist  RedirectMode = "allowlist"
)

// RedirectPolicy sets redirect limits and the opt-in list for cross-origin hops.
type RedirectPolicy struct {
	Mode           RedirectMode
	MaxHops        int
	AllowedOrigins []string
}

// TargetMode distinguishes trusted downstreams from public-only destinations.
type TargetMode string

const (
	TargetTrusted    TargetMode = "trusted"
	TargetPublicOnly TargetMode = "public_only"
)

// TargetPolicy restricts managed requests and, in public-only mode, actual dials.
type TargetPolicy struct {
	Mode           TargetMode
	RequireHTTPS   bool
	AllowedOrigins []string
	AllowedPorts   []uint16
	DeniedCIDRs    []netip.Prefix
}

// DefaultConfig returns a direct, TLS-verifying client configuration with bounded I/O.
func DefaultConfig() Config {
	return Config{
		Timeout: 10 * time.Second, StreamTimeout: 2 * time.Minute, StreamIdleTimeout: 30 * time.Second,
		Transport: TransportConfig{
			DialTimeout: 3 * time.Second, TCPKeepAlive: 30 * time.Second, IdleConnTimeout: 90 * time.Second,
			TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 8 * time.Second, ExpectContinueTimeout: time.Second,
			MaxIdleConns: 100, MaxIdleConnsPerHost: 10, MaxConnsPerHost: 50, MaxResponseHeaderBytes: 64 << 10,
			HTTP2: true, Compression: CompressionAutoGzip, Proxy: ProxyConfig{Mode: ProxyDirect}, TLS: TLSConfig{MinVersion: tls.VersionTLS12},
		},
		Limits: Limits{
			MaxRequestBodyBytes: 10 << 20, MaxResponseBodyBytes: 10 << 20, MaxStreamBodyBytes: 100 << 20,
			MaxDownloadBodyBytes: 1 << 30, MaxErrorPreviewBytes: 4 << 10, MaxMultipartParts: 128, MaxMultipartMetadataBytes: 64 << 10,
		},
		Redirect: RedirectPolicy{Mode: RedirectSameOrigin, MaxHops: 5},
		Retry:    DefaultRetryPolicy(), Logging: defaultLogging(),
		Target: TargetPolicy{Mode: TargetTrusted, RequireHTTPS: true},
	}
}

// ValidateConfig applies the same offline checks as New, without allocating a pool.
func ValidateConfig(cfg Config, opts ...Option) error {
	_, err := planClient(cfg, opts)
	return err
}

type clientPlan struct {
	cfg      Config
	opts     clientOptions
	base     *url.URL
	headers  http.Header
	proxyURL *url.URL
}

func invalidConfig(field string) error {
	return failure("configure "+field, KindRequest, errors.New("invalid value or incompatible options"))
}

func planClient(cfg Config, opts []Option) (clientPlan, error) {
	p := clientPlan{cfg: cfg}
	for _, opt := range opts {
		if opt.apply == nil {
			return p, invalidConfig("option")
		}
		if err := opt.apply(&p.opts); err != nil {
			return p, err
		}
	}
	if p.opts.retry != nil {
		p.cfg.Retry = *p.opts.retry
	}
	if err := validateRetry(p.cfg.Retry); err != nil {
		return p, err
	}
	if err := validateExtensions(cfg); err != nil {
		return p, err
	}
	for _, v := range []struct {
		field string
		bad   bool
	}{
		{"timeout", cfg.Timeout <= 0}, {"stream_timeout", cfg.StreamTimeout < 0}, {"stream_idle_timeout", cfg.StreamIdleTimeout <= 0},
	} {
		if v.bad {
			return p, invalidConfig(v.field)
		}
	}
	l := cfg.Limits
	for _, limit := range []struct {
		field string
		value int64
	}{
		{"max_request_body_bytes", l.MaxRequestBodyBytes}, {"max_response_body_bytes", l.MaxResponseBodyBytes}, {"max_stream_body_bytes", l.MaxStreamBodyBytes},
		{"max_download_body_bytes", l.MaxDownloadBodyBytes}, {"max_error_preview_bytes", l.MaxErrorPreviewBytes}, {"max_multipart_metadata_bytes", l.MaxMultipartMetadataBytes},
	} {
		if limit.value <= 0 || limit.value > 1<<40 {
			return p, invalidConfig("limits." + limit.field)
		}
	}
	if l.MaxMultipartParts <= 0 {
		return p, invalidConfig("limits.max_multipart_parts")
	}
	if l.MaxErrorPreviewBytes > min(l.MaxResponseBodyBytes, l.MaxStreamBodyBytes, l.MaxDownloadBodyBytes) || l.MaxErrorPreviewBytes > 1<<20 {
		return p, invalidConfig("limits.max_error_preview_bytes")
	}
	if cfg.Target.Mode != TargetTrusted && cfg.Target.Mode != TargetPublicOnly || cfg.Target.Mode == TargetPublicOnly && !cfg.Target.RequireHTTPS {
		return p, invalidConfig("target.mode")
	}
	for _, prefix := range cfg.Target.DeniedCIDRs {
		if !prefix.IsValid() || prefix.Addr().Is4In6() {
			return p, invalidConfig("target.denied_cidrs")
		}
	}
	if slices.Contains(cfg.Target.AllowedPorts, 0) {
		return p, invalidConfig("target.allowed_ports")
	}
	if err := validateOrigins(cfg.Target.AllowedOrigins, cfg.Target.RequireHTTPS); err != nil {
		return p, invalidConfig("target.allowed_origins")
	}
	r := cfg.Redirect
	if r.MaxHops < 0 || r.MaxHops > 25 {
		return p, invalidConfig("redirect.max_hops")
	}
	if r.Mode != RedirectNone && r.Mode != RedirectSameOrigin && r.Mode != RedirectAllowlist {
		return p, invalidConfig("redirect.mode")
	}
	if (r.Mode == RedirectAllowlist) != (len(r.AllowedOrigins) != 0) || validateOrigins(r.AllowedOrigins, true) != nil {
		return p, invalidConfig("redirect.allowed_origins")
	}
	if cfg.BaseURL != "" {
		u, err := url.Parse(cfg.BaseURL)
		if err != nil || u.RawQuery != "" || u.ForceQuery || u.Path != "" && u.Path[len(u.Path)-1] != '/' ||
			checkTarget(cfg.Target, u) != nil {
			return p, invalidConfig("base_url")
		}
		p.base = u
	}
	if err := validateIdentity(p); err != nil {
		return p, err
	}
	h, err := normalizeHeaders(cfg.DefaultHeaders)
	if err != nil {
		return p, failure("configure default headers", KindPolicy, err)
	}
	if !safeDefaultHeaders(h, cfg.Target.Mode) {
		return p, invalidConfig("default_headers")
	}
	p.headers = h
	o := p.opts
	if o.dial != nil && o.resolver != nil {
		return p, invalidConfig("transport dialer")
	}
	t := cfg.Transport
	if len(cfg.Target.DeniedCIDRs) != 0 && (o.template != nil || o.borrowed != nil || o.dial != nil || o.proxy != nil || t.Proxy.Mode != ProxyDirect) {
		return p, invalidConfig("target.denied_cidrs")
	}
	if cfg.Target.Mode == TargetPublicOnly && (o.template != nil || o.borrowed != nil || o.dial != nil || o.resolver != nil || o.proxy != nil ||
		t.Proxy.Mode != ProxyDirect || !reflect.DeepEqual(t.TLS, DefaultConfig().Transport.TLS)) {
		return p, invalidConfig("public-only transport")
	}
	if o.template != nil || o.borrowed != nil {
		if !reflect.DeepEqual(t, DefaultConfig().Transport) || o.dial != nil || o.resolver != nil || o.proxy != nil {
			return p, invalidConfig("transport source")
		}
		if o.template != nil && o.template.TLSClientConfig != nil {
			tc := o.template.TLSClientConfig
			if tc.InsecureSkipVerify || tc.MinVersion != 0 && tc.MinVersion < tls.VersionTLS12 {
				return p, invalidConfig("transport template TLS verification")
			}
			if templateIdentity(o.template) && (p.base == nil || p.base.Scheme != "https" || r.Mode != RedirectNone || o.template.Proxy != nil) {
				return p, invalidConfig("transport template identity")
			}
		}
		return p, nil
	}
	for _, v := range []struct {
		field string
		bad   bool
	}{
		{"dial_timeout", t.DialTimeout <= 0}, {"idle_conn_timeout", t.IdleConnTimeout <= 0}, {"tls_handshake_timeout", t.TLSHandshakeTimeout <= 0},
		{"response_header_timeout", t.ResponseHeaderTimeout <= 0}, {"expect_continue_timeout", t.ExpectContinueTimeout < 0},
		{"tcp_keep_alive", t.TCPKeepAlive < 0 && t.TCPKeepAlive != -time.Second}, {"max_idle_conns", t.MaxIdleConns < 0},
		{"max_idle_conns_per_host", t.MaxIdleConnsPerHost < 0}, {"max_conns_per_host", t.MaxConnsPerHost < 0},
		{"max_response_header_bytes", t.MaxResponseHeaderBytes <= 0 || t.MaxResponseHeaderBytes > 1<<30},
		{"compression", t.Compression != CompressionAutoGzip && t.Compression != CompressionIdentity},
	} {
		if v.bad {
			return p, invalidConfig("transport." + v.field)
		}
	}
	if t.TLS.MinVersion != tls.VersionTLS12 && t.TLS.MinVersion != tls.VersionTLS13 {
		return p, invalidConfig("transport.tls.min_version")
	}
	if transportIdentity(t.TLS) {
		if !cfg.Target.RequireHTTPS || len(t.TLS.IdentityOrigins) == 0 || validateOrigins(t.TLS.IdentityOrigins, true) != nil ||
			p.base != nil && !slices.Contains(t.TLS.IdentityOrigins, origin(p.base)) || t.Proxy.Mode != ProxyDirect || o.proxy != nil {
			return p, invalidConfig("transport.tls.identity_origins")
		}
	} else if len(t.TLS.IdentityOrigins) != 0 {
		return p, invalidConfig("transport.tls.identity_origins")
	}
	if t.TLS.ServerName != "" && !validHostname(t.TLS.ServerName) {
		return p, invalidConfig("transport.tls.server_name")
	}
	switch t.Proxy.Mode {
	case ProxyDirect, ProxyEnvironment:
		if t.Proxy.URL != "" || o.proxy != nil && t.Proxy.Mode != ProxyDirect {
			return p, invalidConfig("transport.proxy")
		}
	case ProxyFixed:
		u, err := url.Parse(t.Proxy.URL)
		if o.proxy != nil || err != nil || !validProxyURL(u, false) {
			return p, invalidConfig("transport.proxy.url")
		}
		p.proxyURL = u
	default:
		return p, invalidConfig("transport.proxy.mode")
	}
	return p, nil
}
