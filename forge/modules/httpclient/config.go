package httpclient

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/config"
	client "github.com/RongStudy/forgeGo/toolkit/httpclient"
)

type moduleConfig struct {
	Enabled  bool      `toml:"enabled"`
	Defaults deadlines `toml:"defaults"`
	common
	Services map[string]serviceConfig `toml:"services"`
}

type deadlines struct {
	Timeout           *string `toml:"timeout"`
	StreamTimeout     *string `toml:"stream_timeout"`
	StreamIdleTimeout *string `toml:"stream_idle_timeout"`
}

type common struct {
	Headers   map[string][]string `toml:"headers"`
	Transport commonTransport     `toml:"transport"`
	Limits    limitsPatch         `toml:"limits"`
	Retry     retryPatch          `toml:"retry"`
	Redirect  redirectPatch       `toml:"redirect"`
	Target    targetPatch         `toml:"target"`
	Logging   loggingPatch        `toml:"logging"`
}

type serviceConfig struct {
	BaseURL           *string `toml:"base_url"`
	CredentialBinding *string `toml:"credential_binding"`
	deadlines
	Headers   map[string][]string `toml:"headers"`
	Transport serviceTransport    `toml:"transport"`
	Limits    limitsPatch         `toml:"limits"`
	Retry     retryPatch          `toml:"retry"`
	Redirect  serviceRedirect     `toml:"redirect"`
	Target    serviceTarget       `toml:"target"`
	Logging   loggingPatch        `toml:"logging"`
}

type transportPatch struct {
	DialTimeout            *string    `toml:"dial_timeout"`
	TCPKeepAlive           *string    `toml:"tcp_keep_alive"`
	MaxIdleConns           *int       `toml:"max_idle_conns"`
	MaxIdleConnsPerHost    *int       `toml:"max_idle_conns_per_host"`
	MaxConnsPerHost        *int       `toml:"max_conns_per_host"`
	IdleConnTimeout        *string    `toml:"idle_conn_timeout"`
	TLSHandshakeTimeout    *string    `toml:"tls_handshake_timeout"`
	ResponseHeaderTimeout  *string    `toml:"response_header_timeout"`
	ExpectContinueTimeout  *string    `toml:"expect_continue_timeout"`
	MaxResponseHeaderBytes *int64     `toml:"max_response_header_bytes"`
	HTTP2                  *bool      `toml:"http2"`
	Compression            *string    `toml:"compression"`
	Proxy                  proxyPatch `toml:"proxy"`
}
type commonTransport struct {
	transportPatch
	TLS tlsPatch `toml:"tls"`
}
type serviceTransport struct {
	transportPatch
	TLS identityTLS `toml:"tls"`
}
type proxyPatch struct {
	Mode *string `toml:"mode"`
	URL  *string `toml:"url"`
}
type tlsPatch struct {
	MinVersion *string `toml:"min_version"`
	RootCAFile *string `toml:"root_ca_file"`
}
type identityTLS struct {
	tlsPatch
	ServerName *string  `toml:"server_name"`
	Cert       *string  `toml:"client_cert_file"`
	Key        *string  `toml:"client_key_file"`
	Origins    []string `toml:"identity_origins"`
}
type limitsPatch struct {
	MaxRequest                *int64 `toml:"max_request_body_bytes"`
	MaxResponse               *int64 `toml:"max_response_body_bytes"`
	MaxStream                 *int64 `toml:"max_stream_body_bytes"`
	MaxDownload               *int64 `toml:"max_download_body_bytes"`
	MaxError                  *int64 `toml:"max_error_preview_bytes"`
	MaxParts                  *int   `toml:"max_multipart_parts"`
	MaxMultipartMetadataBytes *int64 `toml:"max_multipart_metadata_bytes"`
}
type retryPatch struct {
	Enabled     *bool    `toml:"enabled"`
	MaxAttempts *int     `toml:"max_attempts"`
	Initial     *string  `toml:"initial_interval"`
	Max         *string  `toml:"max_interval"`
	Multiplier  *float64 `toml:"multiplier"`
	Jitter      *bool    `toml:"jitter"`
	Statuses    []int    `toml:"statuses"`
	Transient   *bool    `toml:"transient_network_errors"`
	Respect     *bool    `toml:"respect_retry_after"`
	Keyed       *bool    `toml:"allow_keyed_non_idempotent"`
}
type redirectPatch struct {
	Mode *string `toml:"mode"`
	Hops *int    `toml:"max_hops"`
}
type serviceRedirect struct {
	redirectPatch
	Origins []string `toml:"allowed_origins"`
}
type targetPatch struct {
	Mode   *string  `toml:"mode"`
	HTTPS  *bool    `toml:"require_https"`
	Ports  []uint16 `toml:"allowed_ports"`
	Denied []string `toml:"denied_cidrs"`
}
type serviceTarget struct {
	targetPatch
	Origins []string `toml:"allowed_origins"`
}
type loggingPatch struct {
	Enabled  *bool    `toml:"enabled"`
	Request  *bool    `toml:"log_request"`
	Response *bool    `toml:"log_response"`
	Body     *bool    `toml:"log_body"`
	MaxBody  *int64   `toml:"max_body_log_bytes"`
	Headers  []string `toml:"redact_headers"`
	Query    []string `toml:"redact_query"`
	JSON     []string `toml:"redact_json_paths"`
	Allow    []string `toml:"body_json_allow_paths"`
}

func (m moduleConfig) defaults() serviceConfig {
	return serviceConfig{deadlines: m.Defaults, Headers: m.Headers, Transport: serviceTransport{transportPatch: m.Transport.transportPatch, TLS: identityTLS{tlsPatch: m.Transport.TLS}}, Limits: m.Limits, Retry: m.Retry, Redirect: serviceRedirect{redirectPatch: m.Redirect}, Target: serviceTarget{targetPatch: m.Target}, Logging: m.Logging}
}

func set[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}
func setList[T any](dst *[]T, src []T) {
	if src != nil {
		*dst = src
	}
}
func field(name, why string) error { return &config.FieldError{Field: name, Reason: why} }

func (s serviceConfig) effective(named bool) (client.Config, error) {
	c := client.DefaultConfig()
	set(&c.BaseURL, s.BaseURL)
	t, limits, retry, redirect, target, log := &c.Transport, &c.Limits, &c.Retry, &c.Redirect, &c.Target, &c.Logging
	for _, d := range []struct {
		name string
		out  *time.Duration
		in   *string
	}{
		{"timeout", &c.Timeout, s.Timeout}, {"stream_timeout", &c.StreamTimeout, s.StreamTimeout}, {"stream_idle_timeout", &c.StreamIdleTimeout, s.StreamIdleTimeout},
		{"transport.dial_timeout", &t.DialTimeout, s.Transport.DialTimeout}, {"transport.tcp_keep_alive", &t.TCPKeepAlive, s.Transport.TCPKeepAlive},
		{"transport.idle_conn_timeout", &t.IdleConnTimeout, s.Transport.IdleConnTimeout}, {"transport.tls_handshake_timeout", &t.TLSHandshakeTimeout, s.Transport.TLSHandshakeTimeout},
		{"transport.response_header_timeout", &t.ResponseHeaderTimeout, s.Transport.ResponseHeaderTimeout}, {"transport.expect_continue_timeout", &t.ExpectContinueTimeout, s.Transport.ExpectContinueTimeout},
		{"retry.initial_interval", &retry.InitialInterval, s.Retry.Initial}, {"retry.max_interval", &retry.MaxInterval, s.Retry.Max},
	} {
		if d.in != nil {
			v, e := time.ParseDuration(*d.in)
			if e != nil {
				name := d.name
				if !named && !strings.Contains(name, ".") {
					name = "defaults." + name
				}
				return c, field(name, "expected Go duration")
			}
			*d.out = v
		}
	}
	set(&t.MaxIdleConns, s.Transport.MaxIdleConns)
	set(&t.MaxIdleConnsPerHost, s.Transport.MaxIdleConnsPerHost)
	set(&t.MaxConnsPerHost, s.Transport.MaxConnsPerHost)
	set(&t.MaxResponseHeaderBytes, s.Transport.MaxResponseHeaderBytes)
	set(&t.HTTP2, s.Transport.HTTP2)
	if v := s.Transport.Compression; v != nil {
		t.Compression = client.CompressionMode(*v)
	}
	if v := s.Transport.Proxy.Mode; v != nil {
		t.Proxy.Mode = client.ProxyMode(*v)
	}
	set(&t.Proxy.URL, s.Transport.Proxy.URL)
	if v := s.Transport.TLS.MinVersion; v != nil {
		switch *v {
		case "1.2":
			t.TLS.MinVersion = tls.VersionTLS12
		case "1.3":
			t.TLS.MinVersion = tls.VersionTLS13
		default:
			return c, field("transport.tls.min_version", "must be 1.2 or 1.3")
		}
	}
	set(&t.TLS.ServerName, s.Transport.TLS.ServerName)
	setList(&t.TLS.IdentityOrigins, s.Transport.TLS.Origins)
	set(&limits.MaxRequestBodyBytes, s.Limits.MaxRequest)
	set(&limits.MaxResponseBodyBytes, s.Limits.MaxResponse)
	set(&limits.MaxStreamBodyBytes, s.Limits.MaxStream)
	set(&limits.MaxDownloadBodyBytes, s.Limits.MaxDownload)
	set(&limits.MaxErrorPreviewBytes, s.Limits.MaxError)
	set(&limits.MaxMultipartParts, s.Limits.MaxParts)
	set(&limits.MaxMultipartMetadataBytes, s.Limits.MaxMultipartMetadataBytes)
	set(&retry.Enabled, s.Retry.Enabled)
	set(&retry.MaxAttempts, s.Retry.MaxAttempts)
	set(&retry.Multiplier, s.Retry.Multiplier)
	set(&retry.Jitter, s.Retry.Jitter)
	setList(&retry.Statuses, s.Retry.Statuses)
	set(&retry.TransientNetworkErrors, s.Retry.Transient)
	set(&retry.RespectRetryAfter, s.Retry.Respect)
	set(&retry.AllowKeyedNonIdempotent, s.Retry.Keyed)
	if v := s.Redirect.Mode; v != nil {
		redirect.Mode = client.RedirectMode(*v)
	}
	set(&redirect.MaxHops, s.Redirect.Hops)
	setList(&redirect.AllowedOrigins, s.Redirect.Origins)
	if v := s.Target.Mode; v != nil {
		target.Mode = client.TargetMode(*v)
	}
	set(&target.RequireHTTPS, s.Target.HTTPS)
	setList(&target.AllowedPorts, s.Target.Ports)
	setList(&target.AllowedOrigins, s.Target.Origins)
	for _, raw := range s.Target.Denied {
		p, e := netip.ParsePrefix(raw)
		if e != nil {
			return c, field("target.denied_cidrs", "expected a CIDR prefix")
		}
		target.DeniedCIDRs = append(target.DeniedCIDRs, p)
	}
	if named && target.Mode == client.TargetTrusted && c.BaseURL == "" {
		return c, field("base_url", "trusted service requires a base URL")
	}
	if !named && redirect.Mode == client.RedirectAllowlist {
		return c, field("redirect.mode", "cross-origin redirects require service-specific configuration")
	}
	set(&log.Enabled, s.Logging.Enabled)
	set(&log.LogRequest, s.Logging.Request)
	set(&log.LogResponse, s.Logging.Response)
	set(&log.LogBody, s.Logging.Body)
	set(&log.MaxBodyLogBytes, s.Logging.MaxBody)
	setList(&log.RedactHeaders, s.Logging.Headers)
	setList(&log.RedactQuery, s.Logging.Query)
	setList(&log.RedactJSONPaths, s.Logging.JSON)
	setList(&log.BodyJSONAllowPaths, s.Logging.Allow)
	c.DefaultHeaders = http.Header(s.Headers)
	tlsFiles := s.Transport.TLS
	for _, item := range []struct {
		name string
		v    *string
	}{{"root_ca_file", tlsFiles.RootCAFile}, {"client_cert_file", tlsFiles.Cert}, {"client_key_file", tlsFiles.Key}} {
		if item.v != nil && *item.v != "" && !filepath.IsAbs(*item.v) {
			return c, field("transport.tls."+item.name, "must be an absolute file path")
		}
	}
	cert, key := deref(tlsFiles.Cert), deref(tlsFiles.Key)
	if (cert == "") != (key == "") {
		return c, field("transport.tls.client_cert_file", "certificate and key must be supplied as a pair")
	}
	if cert != "" {
		t.TLS.Certificates = []tls.Certificate{{}}
	} // presence only, replaced before construction
	if target.Mode == client.TargetPublicOnly && deref(tlsFiles.RootCAFile) != "" {
		return c, field("transport.tls.root_ca_file", "public-only clients use system roots")
	}
	if err := client.ValidateConfig(c); err != nil {
		return c, validationField(err, !named)
	}
	return c, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func validationField(err error, defaults bool) error {
	if e, ok := errors.AsType[*client.Error](err); ok {
		p := strings.TrimPrefix(e.Op(), "configure ")
		p = strings.ReplaceAll(p, " ", "_")
		switch p {
		case "default_headers":
			p = "headers"
		case "retry_policy":
			p = "retry"
		case "logging_body_limit":
			p = "logging.max_body_log_bytes"
		}
		if defaults && (p == "timeout" || p == "stream_timeout" || p == "stream_idle_timeout") {
			p = "defaults." + p
		}
		return field(p, "invalid value or incompatible options")
	}
	return field("", "invalid HTTP client configuration")
}

func (m *moduleConfig) Validate() error {
	if _, err := m.defaults().effective(false); err != nil {
		return err
	}
	for _, n := range serviceNames(m.Services) {
		if _, err := m.Services[n].effective(true); err != nil {
			if f, ok := errors.AsType[*config.FieldError](err); ok {
				return field("services."+n+"."+f.Field, f.Reason)
			}
			return field("services."+n, "invalid configuration")
		}
	}
	return nil
}

func trustedRoots(pem []byte) (*x509.CertPool, error) {
	pool, err := x509.SystemCertPool()
	if err != nil {
		return nil, err
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("no valid root certificate")
	}
	return pool, nil
}
