// Package gin adapts Gin to an explicitly owned net/http server.
package gin

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/config"
)

// CORSConfig allows only explicit origin matching unless a credential-free
// wildcard is configured. No headers or query parameters are logged.
type CORSConfig struct {
	Origins     []string `toml:"origins"`
	Methods     []string `toml:"methods"`
	Headers     []string `toml:"headers"`
	Credentials bool     `toml:"credentials"`
}

// Config controls the server, trust boundaries, timeouts and optional CORS.
type Config struct {
	Enabled           bool       `toml:"enabled"`
	Network           string     `toml:"network"`
	Addr              string     `toml:"addr"`
	Mode              string     `toml:"mode"`
	ReadTimeout       string     `toml:"read_timeout"`
	ReadHeaderTimeout string     `toml:"read_header_timeout"`
	WriteTimeout      string     `toml:"write_timeout"`
	IdleTimeout       string     `toml:"idle_timeout"`
	MaxHeaderBytes    int        `toml:"max_header_bytes"`
	ShutdownTimeout   string     `toml:"shutdown_timeout"`
	TrustedProxies    []string   `toml:"trusted_proxies"`
	TrustRequestID    bool       `toml:"trust_request_id"`
	LivePath          string     `toml:"live_path"`
	ReadyPath         string     `toml:"ready_path"`
	CORS              CORSConfig `toml:"cors"`
}

// DefaultConfig enables a loopback HTTP server with bounded I/O and no proxy trust.
func DefaultConfig() Config {
	return Config{Enabled: true, Network: "tcp", Addr: "127.0.0.1:8080", ReadTimeout: "10s", ReadHeaderTimeout: "5s", WriteTimeout: "30s", IdleTimeout: "60s", MaxHeaderBytes: 1 << 20, ShutdownTimeout: "15s", LivePath: "/health/live", ReadyPath: "/health/ready"}
}

// Validate checks all settings without touching listeners or Gin process globals.
func (c Config) Validate() error {
	if !c.Enabled {
		return nil
	}
	bad := func(f, r string) error { return &config.FieldError{Field: f, Reason: r} }
	if c.Network != "tcp" && c.Network != "tcp4" && c.Network != "tcp6" {
		return bad("network", "must be tcp, tcp4 or tcp6")
	}
	if _, p, e := net.SplitHostPort(c.Addr); e != nil || p == "" {
		return bad("addr", "must have host:port form")
	}
	if c.Mode != "" && c.Mode != "debug" && c.Mode != "release" && c.Mode != "test" {
		return bad("mode", "must be debug, release, test or empty")
	}
	for _, item := range []struct{ k, v string }{{"read_timeout", c.ReadTimeout}, {"read_header_timeout", c.ReadHeaderTimeout}, {"write_timeout", c.WriteTimeout}, {"idle_timeout", c.IdleTimeout}, {"shutdown_timeout", c.ShutdownTimeout}} {
		if d, e := time.ParseDuration(item.v); e != nil || d <= 0 {
			return bad(item.k, "must be a positive duration")
		}
	}
	if c.MaxHeaderBytes <= 0 {
		return bad("max_header_bytes", "must be positive")
	}
	for _, p := range c.TrustedProxies {
		if _, e := prefix(p); e != nil {
			return bad("trusted_proxies", "requires IP addresses or CIDR prefixes")
		}
	}
	if c.TrustRequestID && len(c.TrustedProxies) == 0 {
		return bad("trust_request_id", "requires explicitly trusted proxies")
	}
	for _, item := range []struct{ k, v string }{{"live_path", c.LivePath}, {"ready_path", c.ReadyPath}} {
		if item.v != "" && (!strings.HasPrefix(item.v, "/") || strings.ContainsAny(item.v, "* :?#\r\n\t")) {
			return bad(item.k, "must be an absolute static HTTP path or empty")
		}
	}
	if c.LivePath != "" && c.LivePath == c.ReadyPath {
		return bad("ready_path", "must differ from live_path")
	}
	for _, origin := range c.CORS.Origins {
		if origin == "*" {
			if c.CORS.Credentials {
				return bad("cors.origins", "wildcard cannot allow credentials")
			}
			continue
		}
		u, e := url.Parse(origin)
		if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return bad("cors.origins", "requires exact http/https origins without path or credentials")
		}
	}
	for _, group := range []struct {
		k      string
		values []string
	}{{"cors.methods", c.CORS.Methods}, {"cors.headers", c.CORS.Headers}} {
		for _, v := range group.values {
			if !headerToken(v) {
				return bad(group.k, "must contain valid HTTP tokens")
			}
		}
	}
	return nil
}
func prefix(v string) (netip.Prefix, error) {
	p, e := netip.ParsePrefix(v)
	if e == nil {
		return p, nil
	}
	a, err := netip.ParseAddr(v)
	if err != nil || a.Zone() != "" {
		return netip.Prefix{}, fmt.Errorf("invalid proxy address")
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}
func headerToken(v string) bool {
	if v == "" {
		return false
	}
	for _, r := range v {
		if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || strings.ContainsRune("!#$%&'*+-.^_`|~", r)) {
			return false
		}
	}
	return true
}
