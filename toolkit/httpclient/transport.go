package httpclient

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"slices"
)

func transportIdentity(c TLSConfig) bool { return len(c.Certificates) != 0 || c.ServerName != "" }

func templateIdentity(t *http.Transport) bool {
	c := t.TLSClientConfig
	return c != nil && (len(c.Certificates) != 0 || c.GetClientCertificate != nil || c.ServerName != "")
}

func validProxyURL(u *url.URL, allowCredentials bool) bool {
	if u == nil || u.Opaque != "" || !allowCredentials && u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		u.Path != "" && u.Path != "/" || u.RawPath != "" {
		return false
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
		_, _, ok := authority(u)
		return ok
	}
	return false
}

func cloneCertificates(in []tls.Certificate) []tls.Certificate {
	out := slices.Clone(in)
	for i := range out {
		c := &out[i]
		c.Certificate = slices.Clone(c.Certificate)
		for j := range c.Certificate {
			c.Certificate[j] = slices.Clone(c.Certificate[j])
		}
		c.OCSPStaple = slices.Clone(c.OCSPStaple)
		c.SignedCertificateTimestamps = slices.Clone(c.SignedCertificateTimestamps)
		for j := range c.SignedCertificateTimestamps {
			c.SignedCertificateTimestamps[j] = slices.Clone(c.SignedCertificateTimestamps[j])
		}
		c.SupportedSignatureAlgorithms = slices.Clone(c.SupportedSignatureAlgorithms)
		// PrivateKey and Leaf are externally supplied and must remain immutable.
	}
	return out
}

func makeTransport(p clientPlan, life context.Context) (http.RoundTripper, *http.Transport) {
	if p.opts.borrowed != nil {
		return p.opts.borrowed, nil
	}
	if p.opts.template != nil {
		t := p.opts.template.Clone()
		if c := t.TLSClientConfig; c != nil {
			c.Certificates = cloneCertificates(c.Certificates)
			if c.RootCAs != nil {
				c.RootCAs = c.RootCAs.Clone()
			}
			c.NextProtos = slices.Clone(c.NextProtos)
			c.CipherSuites = slices.Clone(c.CipherSuites)
			c.CurvePreferences = slices.Clone(c.CurvePreferences)
		}
		if t.DialContext == nil && t.Dial == nil {
			t.DialContext = (&net.Dialer{}).DialContext
		}
		if t.DialContext != nil {
			t.DialContext = bindDial(life, t.DialContext)
		}
		if t.DialTLSContext != nil {
			t.DialTLSContext = bindDial(life, t.DialTLSContext)
		}
		return withCompression(t, !t.DisableCompression), t
	}
	c := p.cfg.Transport
	d := &net.Dialer{Timeout: c.DialTimeout, KeepAlive: c.TCPKeepAlive, Resolver: p.opts.resolver}
	dial := dialFunc(d.DialContext)
	if p.opts.dial != nil {
		dial = p.opts.dial
	}
	if p.cfg.Target.Mode == TargetPublicOnly || (len(p.cfg.Target.DeniedCIDRs) != 0 && c.Proxy.Mode == ProxyDirect && p.opts.proxy == nil && p.opts.dial == nil) {
		resolver := p.opts.resolver
		if resolver == nil {
			resolver = &net.Resolver{}
		}
		dial = guardedDial(p.cfg.Target, resolver.LookupNetIP, dial)
	}
	boundedDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, c.DialTimeout)
		defer cancel()
		return dial(ctx, network, addr)
	}
	tlsConfig := &tls.Config{MinVersion: c.TLS.MinVersion, ServerName: c.TLS.ServerName, Certificates: cloneCertificates(c.TLS.Certificates)}
	if c.TLS.RootCAs != nil {
		tlsConfig.RootCAs = c.TLS.RootCAs.Clone()
	}
	protocols := &http.Protocols{}
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(c.HTTP2)
	t := &http.Transport{
		DialContext: bindDial(life, boundedDial), TLSClientConfig: tlsConfig, Protocols: protocols,
		MaxIdleConns: c.MaxIdleConns, MaxIdleConnsPerHost: c.MaxIdleConnsPerHost, MaxConnsPerHost: c.MaxConnsPerHost,
		IdleConnTimeout: c.IdleConnTimeout, TLSHandshakeTimeout: c.TLSHandshakeTimeout,
		ResponseHeaderTimeout: c.ResponseHeaderTimeout, ExpectContinueTimeout: c.ExpectContinueTimeout,
		MaxResponseHeaderBytes: c.MaxResponseHeaderBytes,
	}
	switch c.Proxy.Mode {
	case ProxyEnvironment:
		t.Proxy = http.ProxyFromEnvironment
	case ProxyFixed:
		t.Proxy = http.ProxyURL(p.proxyURL)
	}
	if p.opts.proxy != nil {
		t.Proxy = func(req *http.Request) (*url.URL, error) {
			view := req.Clone(req.Context())
			view.Body, view.GetBody = nil, nil
			u, err := p.opts.proxy(view)
			if err != nil || u == nil {
				return nil, err
			}
			if !validProxyURL(u, true) {
				return nil, failure("proxy", KindPolicy, errTarget)
			}
			return u, nil
		}
	}
	return withCompression(t, c.Compression == CompressionAutoGzip), t
}

// The standard transport may detach dials from individual request cancellation
// for pool reuse. The owned transport's dials still belong to its lifetime.
func bindDial(life context.Context, dial dialFunc) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if life.Err() != nil {
			return nil, ErrClientClosed
		}
		ctx, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(life, cancel)
		defer cancel()
		defer stop()
		conn, err := dial(ctx, network, addr)
		if err == nil && life.Err() != nil {
			if conn != nil {
				_ = conn.Close()
			}
			return nil, ErrClientClosed
		}
		return conn, err
	}
}
