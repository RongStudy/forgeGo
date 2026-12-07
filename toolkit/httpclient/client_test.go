package httpclient

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func clientFor(t *testing.T, cfg Config, opts ...Option) *Client {
	t.Helper()
	c, err := New(cfg, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := c.Shutdown(ctx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	})
	return c
}

func tlsConfigFor(server *httptest.Server) Config {
	cfg := DefaultConfig()
	cfg.BaseURL = server.URL + "/"
	cfg.Transport.TLS.RootCAs = server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	return cfg
}

func TestManagedJSONPreparesNativeRequests(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if err := r.Body.Close(); err != nil {
				t.Error(err)
			}
		}()
		b, err := io.ReadAll(r.Body)
		if err != nil || string(b) != `{"ok":true}` || r.Method != http.MethodPatch || r.URL.EscapedPath() != "/v1/items/a%20b" ||
			!reflect.DeepEqual(r.URL.Query()["id"], []string{"2", "3"}) || !reflect.DeepEqual(r.Header.Values("X-Source"), []string{"test", "test2"}) {
			t.Errorf("request: %s %s %s %v err=%v", r.Method, r.URL, b, r.Header.Values("X-Source"), err)
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.Header().Set("X-Source", "upstream")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()
	cfg := tlsConfigFor(server)
	cfg.BaseURL = server.URL + "/v1/"
	cfg.DefaultHeaders = http.Header{"X-Source": {"default"}}
	c := clientFor(t, cfg)
	cfg.DefaultHeaders.Set("X-Source", "mutated")
	req, err := c.NewRequest(t.Context(), http.MethodPatch, "items/{id}?id=1", WithPathParams(map[string]string{"id": "a b"}),
		WithQuery(url.Values{"id": {"2", "3"}}), WithHeaders(http.Header{"x-source": {"test", "test2"}}), WithBody(JSON(map[string]bool{"ok": true})))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]bool
	meta, err := c.DoJSON(req, &out)
	if err != nil || !out["ok"] || meta.Attempts != 1 || meta.RetryCount != 0 || meta.StatusCode != 200 {
		t.Fatalf("meta=%v out=%v err=%v", meta, out, err)
	}
	meta.Headers().Set("X-Source", "changed")
	if meta.Headers().Get("X-Source") != "upstream" {
		t.Fatal("response metadata exposes mutable headers")
	}
}

func TestNativeResponseAndCheckedHelpers(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fail":
			w.Header().Set("Set-Cookie", "secret=value")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, "secret-text")
		case "/head":
			w.Header().Set("Content-Length", "99999999999")
		case "/empty":
			w.WriteHeader(http.StatusNoContent)
		case "/reset":
			w.WriteHeader(http.StatusResetContent)
		case "/cached":
			w.WriteHeader(http.StatusNotModified)
		case "/trailing":
			_, _ = io.WriteString(w, "1 2")
		case "/spaces":
			_, _ = io.WriteString(w, "   ")
		default:
			_, _ = io.WriteString(w, "1")
		}
	}))
	defer s.Close()
	cfg := tlsConfigFor(s)
	cfg.Limits.MaxErrorPreviewBytes = 4
	c := clientFor(t, cfg)
	request := func(method, path string) *http.Request {
		t.Helper()
		r, err := c.NewRequest(t.Context(), method, path)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for _, do := range []func(*http.Request, ...CallOption) (*http.Response, error){c.Do, c.Stream} {
		res, err := do(request(http.MethodGet, "fail"))
		if err != nil || res.StatusCode != 503 {
			t.Fatalf("raw response: %v, %v", res, err)
		}
		p, err := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if err != nil || string(p) != "secret-text" {
			t.Fatalf("raw body: %q %v", p, err)
		}
	}
	_, _, err := c.DoBytes(request(http.MethodGet, "fail"))
	e, ok := errors.AsType[*Error](err)
	if !ok || e.Kind() != KindHTTPStatus || e.Meta().Headers().Get("Set-Cookie") != "secret=value" {
		t.Fatalf("status error: %v", err)
	}
	if preview, truncated := e.Preview(); string(preview) != "secr" || !truncated || strings.Contains(fmt.Sprintf("%#v %v", e, e), "secr") {
		t.Fatalf("preview/diagnostics: %q %t %#v", preview, truncated, e)
	}
	for _, tc := range []struct{ method, path string }{{http.MethodHead, "head"}, {http.MethodGet, "empty"}, {http.MethodGet, "reset"}} {
		out := 42
		if _, err := c.DoJSON(request(tc.method, tc.path), &out); err != nil || out != 42 {
			t.Errorf("empty %s: %d %v", tc.path, out, err)
		}
	}
	if _, _, err := c.DoText(request(http.MethodGet, "cached")); err == nil {
		t.Fatal("304 treated as a success")
	}
	for _, path := range []string{"trailing", "spaces"} {
		var out int
		_, err := c.DoJSON(request(http.MethodGet, path), &out)
		if e, ok := errors.AsType[*Error](err); !ok || e.Kind() != KindDecode {
			t.Fatalf("decode %s: %v", path, err)
		}
	}
	// An application decoder sees a live context even after pulling all bytes.
	_, err = c.DoDecode(request(http.MethodGet, "value"), new(int), func(ctx context.Context, _ ResponseMeta, r io.Reader, _ any) error {
		if _, err := io.ReadAll(r); err != nil {
			return err
		}
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBodyLimitsExactAndUnknownLength(t *testing.T) {
	for _, value := range []string{"123", "1234"} {
		t.Run(value, func(t *testing.T) {
			for _, compress := range []bool{false, true} {
				s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if compress {
						w.Header().Set("Content-Encoding", "gzip")
						gz := gzip.NewWriter(w)
						_, _ = io.WriteString(gz, value)
						_ = gz.Close()
						return
					}
					w.(http.Flusher).Flush() // unknown Content-Length
					_, _ = io.WriteString(w, value)
				}))
				c := clientFor(t, tlsConfigFor(s))
				r, err := c.NewRequest(t.Context(), http.MethodGet, "/")
				if err != nil {
					t.Fatal(err)
				}
				data, _, err := c.DoBytes(r, WithResponseLimit(3))
				s.Close()
				if value == "123" && (string(data) != "123" || err != nil) || value != "123" && (data != nil || !errors.Is(err, ErrResponseTooLarge)) {
					t.Fatalf("gzip=%t data=%q err=%v", compress, data, err)
				}
			}
		})
	}
}

type countedReader struct {
	io.Reader
	closed atomic.Int32
}

func (r *countedReader) Close() error { r.closed.Add(1); return nil }

func TestRequestReplayFactoryAndReservedHeaders(t *testing.T) {
	var calls, opens atomic.Int32
	var source *countedReader
	const secret = "not-for-diagnostics"
	cfg := DefaultConfig()
	cfg.Limits.MaxRequestBodyBytes = 3
	c := clientFor(t, cfg, WithRoundTripper(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		if req.GetBody != nil {
			t.Error("native attempt received replay factory")
		}
		_, err := io.ReadAll(req.Body)
		_ = req.Body.Close()
		return nil, err
	})))
	r, err := c.NewRequest(t.Context(), http.MethodPost, "https://example.test/", WithBody(Replayable(func(ctx context.Context) (io.ReadCloser, error) {
		opens.Add(1)
		if _, ok := ctx.Deadline(); !ok {
			t.Error("factory did not receive call deadline")
		}
		source = &countedReader{Reader: strings.NewReader(secret)}
		return source, nil
	}, "text/plain", -1)))
	if err != nil || opens.Load() != 0 || r.GetBody == nil {
		t.Fatalf("construction: %v opens=%d", err, opens.Load())
	}
	if _, err := c.Do(r); !errors.Is(err, ErrRequestTooLarge) || calls.Load() != 1 || source.closed.Load() != 1 {
		t.Fatalf("bounded send: calls=%d err=%v", calls.Load(), err)
	}
	for _, name := range []string{"Idempotency-Key", "x-idempotency-key", "IDEMPOTENCY-KEY"} {
		body := &countedReader{Reader: strings.NewReader("x")}
		r, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://example.test/", body)
		r.Header[name] = nil // Go's native transport treats a present empty marker specially.
		if _, err := c.Do(r); !errors.Is(err, ErrReservedHeader) || body.closed.Load() != 1 || calls.Load() != 1 {
			t.Fatalf("reserved %s: %v close=%d", name, err, body.closed.Load())
		}
		if _, err := c.NewRequest(t.Context(), http.MethodPost, "https://example.test/", WithHeaders(r.Header)); !errors.Is(err, ErrReservedHeader) {
			t.Fatalf("construct reserved: %v", err)
		}
	}
}

func TestTransportSelectionAndBorrowedOwnership(t *testing.T) {
	rt := &ownedRecordingTransport{}
	cfg := DefaultConfig()
	cfg.Transport.MaxIdleConns++
	if err := ValidateConfig(cfg, WithRoundTripper(rt)); err == nil {
		t.Fatal("conflicting transport accepted")
	}
	if err := ValidateConfig(DefaultConfig(), WithRoundTripper((*ownedRecordingTransport)(nil))); err == nil {
		t.Fatal("typed nil transport accepted")
	}
	c1 := clientFor(t, DefaultConfig(), WithRoundTripper(rt))
	c2 := clientFor(t, DefaultConfig(), WithRoundTripper(rt))
	native, err := c1.UnsafeHTTPClient()
	if err != nil {
		t.Fatal(err)
	}
	escapedTransport := native.Transport
	native.Transport = nil
	native.Timeout = time.Nanosecond
	c1.CloseIdleConnections()
	if err := c1.Shutdown(t.Context()); err != nil || rt.closed.Load() != 0 {
		t.Fatalf("borrowed transport closed: %v", err)
	}
	escapedRequest, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.test/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := escapedTransport.RoundTrip(escapedRequest); !errors.Is(err, ErrClientClosed) {
		if res != nil {
			_ = res.Body.Close()
		}
		t.Fatalf("native escape accepted a new request after shutdown: %v", err)
	}
	r, _ := c2.NewRequest(t.Context(), http.MethodGet, "https://example.test/")
	if p, _, err := c2.DoText(r); p != "ok" || err != nil {
		t.Fatalf("second owner: %q %v", p, err)
	}
	template := &http.Transport{MaxIdleConns: 19}
	c3 := clientFor(t, DefaultConfig(), WithTransport(template))
	c4 := clientFor(t, DefaultConfig(), WithTransport(template))
	if c3.owned == c4.owned || c3.owned == template || c3.owned.MaxIdleConns != 19 {
		t.Fatal("templates must give independent pools")
	}
}

type ownedRecordingTransport struct{ closed atomic.Int32 }

func (r *ownedRecordingTransport) CloseIdleConnections() { r.closed.Add(1) }
func (r *ownedRecordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		_ = req.Body.Close()
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok"))}, nil
}

func TestH1H2ReuseAndConfiguredRoots(t *testing.T) {
	for _, h2 := range []bool{false, true} {
		t.Run(fmt.Sprint(h2), func(t *testing.T) {
			var dials atomic.Int32
			s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.Proto) }))
			s.EnableHTTP2 = true
			s.Config.ConnState = func(_ net.Conn, state http.ConnState) {
				if state == http.StateNew {
					dials.Add(1)
				}
			}
			s.StartTLS()
			defer s.Close()
			cfg := tlsConfigFor(s)
			cfg.Transport.HTTP2 = h2
			c := clientFor(t, cfg)
			proto := "HTTP/1.1"
			if h2 {
				proto = "HTTP/2.0"
			}
			for range 3 {
				r, _ := c.NewRequest(t.Context(), http.MethodGet, "/")
				text, _, err := c.DoText(r)
				if text != proto || err != nil {
					t.Fatalf("protocol=%q err=%v", text, err)
				}
			}
			if dials.Load() != 1 {
				t.Fatalf("want reused connection, got %d", dials.Load())
			}
			// H2's protocol loop may still be retiring the stream after body EOF.
			// Test immediate idle removal only on the deterministic H1 path.
			if h2 {
				return
			}
			c.CloseIdleConnections()
			r, _ := c.NewRequest(t.Context(), http.MethodGet, "/")
			if _, _, err := c.DoText(r); err != nil || dials.Load() != 2 {
				t.Fatalf("close idle: %d %v", dials.Load(), err)
			}
		})
	}
}

func TestRedirectBoundaries(t *testing.T) {
	var cross atomic.Int32
	b := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { cross.Add(1) }))
	defer b.Close()
	a := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/same" {
			http.Redirect(w, r, "/end", http.StatusFound)
		} else if r.URL.Path == "/cross" {
			http.Redirect(w, r, b.URL+"/", http.StatusFound)
		} else {
			_, _ = io.WriteString(w, "end")
		}
	}))
	defer a.Close()
	c := clientFor(t, tlsConfigFor(a))
	r, _ := c.NewRequest(t.Context(), http.MethodGet, "/same")
	if p, _, err := c.DoText(r); p != "end" || err != nil {
		t.Fatalf("same origin: %q %v", p, err)
	}
	r, _ = c.NewRequest(t.Context(), http.MethodGet, "/cross", WithHeaders(http.Header{"Authorization": {"Bearer secret"}}))
	res, err := c.Do(r)
	if err != nil || res.StatusCode != 302 || cross.Load() != 0 {
		t.Fatalf("cross origin: %v %v hit=%d", res, err, cross.Load())
	}
	_ = res.Body.Close()
	cfg := tlsConfigFor(a)
	cfg.Redirect = RedirectPolicy{Mode: RedirectAllowlist, MaxHops: 2, AllowedOrigins: []string{b.URL}}
	c = clientFor(t, cfg)
	r, _ = c.NewRequest(t.Context(), http.MethodGet, "/cross")
	res, err = c.Stream(r)
	if err == nil || res == nil || res.StatusCode != 302 || cross.Load() != 0 {
		t.Fatalf("redirect policy error: %v %v", res, err)
	}
	if _, err := res.Body.Read(make([]byte, 1)); err == nil {
		t.Fatal("redirect rejection returned an open body")
	}
}

func TestPublicTargetValidationAndPinnedDial(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Target.Mode = TargetPublicOnly
	c := clientFor(t, cfg)
	for _, target := range []string{"https://127.0.0.1/", "https://[::ffff:127.0.0.1]/", "https://100.64.0.1/", "https://example.test:8443/", "http://example.test/", "//example.test/"} {
		if _, err := c.NewRequest(t.Context(), http.MethodGet, target); err == nil {
			t.Errorf("allowed invalid target %s", target)
		}
	}
	if _, err := c.UnsafeHTTPClient(); !errors.Is(err, ErrNativeAccessDenied) {
		t.Fatal(err)
	}
	if _, err := c.RoundTripper(); !errors.Is(err, ErrNativeAccessDenied) {
		t.Fatal(err)
	}
	wantErr := errors.New("dial observation")
	var target string
	dial := func(_ context.Context, _, addr string) (net.Conn, error) { target = addr; return nil, wantErr }
	lookup := func(addrs ...string) lookupIPFunc {
		return func(context.Context, string, string) ([]netip.Addr, error) {
			var out []netip.Addr
			for _, addr := range addrs {
				out = append(out, netip.MustParseAddr(addr))
			}
			return out, nil
		}
	}
	if _, err := guardedDial(cfg.Target, lookup("8.8.8.8", "127.0.0.1"), dial)(t.Context(), "tcp", "example.test:443"); err == nil || target != "" {
		t.Fatalf("mixed resolution not rejected: %q %v", target, err)
	}
	if _, err := guardedDial(cfg.Target, lookup("8.8.8.8"), dial)(t.Context(), "tcp", "example.test:443"); !errors.Is(err, wantErr) || target != "8.8.8.8:443" {
		t.Fatalf("dial not pinned: %q %v", target, err)
	}
}

func TestStreamIdleAndShutdown(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer s.Close()
	cfg := tlsConfigFor(s)
	cfg.StreamTimeout, cfg.StreamIdleTimeout = 0, 35*time.Millisecond
	c := clientFor(t, cfg)
	r, _ := c.NewRequest(t.Context(), http.MethodGet, "/")
	res, err := c.Stream(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := res.Body.Read(make([]byte, 1)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("idle read: %v", err)
	}
	_ = res.Body.Close()
	r, _ = c.NewRequest(t.Context(), http.MethodGet, "/")
	res, err = c.Stream(r)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := c.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("undrained stream: %v", err)
	}
	if _, err := res.Body.Read(make([]byte, 1)); !errors.Is(err, ErrClientClosed) {
		t.Fatalf("shutdown cause: %v", err)
	}
	_ = res.Body.Close()
}

func TestFixedProxyAndTLSFailureClassification(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Host != "backend.example.test" || !req.URL.IsAbs() {
			t.Errorf("proxy did not receive absolute downstream URL")
		}
		_, _ = io.WriteString(w, "local proxy")
	}))
	defer proxy.Close()
	cfg := DefaultConfig()
	cfg.Target.RequireHTTPS = false
	cfg.Transport.Proxy = ProxyConfig{Mode: ProxyFixed, URL: proxy.URL}
	c := clientFor(t, cfg)
	req, _ := c.NewRequest(t.Context(), http.MethodGet, "http://backend.example.test/status")
	if p, _, err := c.DoText(req); p != "local proxy" || err != nil {
		t.Fatalf("proxy: %q %v", p, err)
	}
	cfg.Target.Mode, cfg.Target.RequireHTTPS = TargetPublicOnly, true
	if err := ValidateConfig(cfg); err == nil {
		t.Fatal("public-only proxy must fail at validation")
	}

	s := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer s.Close()
	c = clientFor(t, DefaultConfig())
	req, _ = c.NewRequest(t.Context(), http.MethodGet, s.URL)
	if _, err := c.Do(req); err == nil {
		t.Fatal("untrusted TLS server accepted")
	} else if e, ok := errors.AsType[*Error](err); !ok || e.Kind() != KindTLS {
		t.Fatalf("want TLS error, got %v", err)
	}
}

func TestHeaderDeadlineAndOriginalCancellation(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer s.Close()
	cfg := DefaultConfig()
	cfg.Target.RequireHTTPS = false
	cfg.Transport.ResponseHeaderTimeout = 40 * time.Millisecond
	c := clientFor(t, cfg)
	req, _ := c.NewRequest(t.Context(), http.MethodGet, s.URL)
	if _, err := c.Do(req); err == nil {
		t.Fatal("response header timeout not enforced")
	} else if e, ok := errors.AsType[*Error](err); !ok || e.Kind() != KindTimeout {
		t.Fatalf("want timeout category, got %v", err)
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	why := errors.New("private cancellation cause")
	req, _ = c.NewRequest(ctx, http.MethodGet, s.URL)
	cancel(why)
	if _, err := c.Do(req); !errors.Is(err, context.Canceled) || !errors.Is(err, why) || strings.Contains(err.Error(), why.Error()) {
		t.Fatalf("cancellation chain: %v", err)
	}
}

func TestRegistryAndConcurrentCalls(t *testing.T) {
	transport := &ownedRecordingTransport{}
	a := clientFor(t, DefaultConfig(), WithRoundTripper(transport))
	b := clientFor(t, DefaultConfig(), WithRoundTripper(transport))
	m := map[string]*Client{"storage": b}
	r, err := NewRegistry(a, m)
	if err != nil {
		t.Fatal(err)
	}
	delete(m, "storage")
	if _, err := NewRegistry(a, nil); err == nil {
		t.Fatal("multiple registry owners permitted")
	}
	after, err := r.Get("storage")
	if err != nil || after != b || !reflect.DeepEqual(r.Names(), []string{"default", "storage"}) {
		t.Fatalf("registry: %v", err)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			req, err := b.NewRequest(t.Context(), http.MethodPost, "https://example.test/", WithBody(Bytes([]byte("x"), "text/plain")))
			if err != nil {
				t.Error(err)
				return
			}
			p, _, err := b.DoBytes(req)
			if err != nil || !bytes.Equal(p, []byte("ok")) {
				t.Errorf("concurrent result: %q %v", p, err)
			}
		})
	}
	wg.Wait()
	if err := r.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Default(); !errors.Is(err, ErrClientClosed) {
		t.Fatal(err)
	}
}
