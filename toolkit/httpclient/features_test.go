package httpclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestKeyedRetryAndExtensions(t *testing.T) {
	var seen []string
	attempts, auths := 0, 0
	policy := DefaultRetryPolicy()
	policy.Enabled = true
	policy.AllowKeyedNonIdempotent = true
	policy.InitialInterval = time.Millisecond
	policy.Jitter = false
	cfg := DefaultConfig()
	cfg.BaseURL = "https://example.test/"
	c := clientFor(t, cfg, WithRetryPolicy(policy), WithBeforeRequest(func(*http.Request) error { seen = append(seen, "before"); return nil }),
		WithAuthenticator(Bearer(func(context.Context) (string, error) { auths++; seen = append(seen, "auth"); return "fixture", nil })),
		WithSigner(SignerFunc(func(r *http.Request, _ AttemptInfo) error {
			seen = append(seen, "sign")
			if r.Header.Get("Idempotency-Key") != "order-42" {
				t.Error("key absent during signing")
			}
			return nil
		})),
		WithRetryHook(func(_ context.Context, e RetryEvent) { seen = append(seen, string(e.Phase)) }),
		WithBeforeDecode(func(context.Context, ResponseMeta) error { seen = append(seen, "decode"); return nil }),
		WithRoundTripper(roundTripFunc(func(r *http.Request) (*http.Response, error) {
			attempts++
			seen = append(seen, "wire")
			if r.GetBody != nil {
				t.Error("factory leaked to native")
			}
			b, e := io.ReadAll(r.Body)
			_ = r.Body.Close()
			if e != nil || string(b) != "payload" || r.Header.Get("Authorization") != "Bearer fixture" {
				t.Errorf("bad attempt: %q %v", b, e)
			}
			code := 503
			if attempts == 2 {
				code = 200
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
		})))
	r, e := c.NewRequest(t.Context(), http.MethodPost, "order", WithBody(Text("payload")))
	if e != nil {
		t.Fatal(e)
	}
	var out map[string]bool
	m, e := c.DoJSON(r, &out, WithIdempotencyKey("order-42"))
	if e != nil || m.Attempts != 2 || m.RetryCount != 1 || auths != 2 || !out["ok"] {
		t.Fatalf("retry: %+v %v %v", m, out, e)
	}
	want := []string{"before", "auth", "sign", "wire", "scheduled", "started", "auth", "sign", "wire", "decode"}
	if !reflect.DeepEqual(seen, want) {
		t.Fatalf("order: %v", seen)
	}
}

func TestRetryGuardAndExhaustion(t *testing.T) {
	policy := DefaultRetryPolicy()
	policy.Enabled = true
	policy.InitialInterval = time.Millisecond
	policy.MaxAttempts = 2
	var calls atomic.Int32
	rt := WithRoundTripper(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("retry"))}, nil
	}))
	c := clientFor(t, DefaultConfig(), rt, WithRetryPolicy(policy))
	makeReq := func(method string, opts ...RequestOption) *http.Request {
		r, e := c.NewRequest(t.Context(), method, "https://example.test/", opts...)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	if _, err := c.DoJSON(makeReq(http.MethodPost), nil); err == nil || errors.Is(err, ErrRetryExhausted) || calls.Load() != 1 {
		t.Fatalf("POST retry: %d %v", calls.Load(), err)
	}
	if _, err := c.DoJSON(makeReq(http.MethodPut, WithBody(Reader(strings.NewReader("x"), "text/plain"))), nil); err == nil || errors.Is(err, ErrRetryExhausted) || calls.Load() != 2 {
		t.Fatalf("one shot retry: %d %v", calls.Load(), err)
	}
	if _, err := c.DoJSON(makeReq(http.MethodGet), nil); !errors.Is(err, ErrRetryExhausted) || calls.Load() != 4 {
		t.Fatalf("exhaustion: %d %v", calls.Load(), err)
	} else {
		e, _ := errors.AsType[*Error](err)
		if e == nil || len(e.Attempts()) != 2 {
			t.Fatalf("missing attempts: %v", err)
		}
	}
	res, err := c.Stream(makeReq(http.MethodGet))
	if err != nil || res.StatusCode != 503 {
		t.Fatalf("raw status after retries: %v %v", res, err)
	}
	_ = res.Body.Close()
	_, err = c.Do(makeReq(http.MethodGet), WithCallBeforeAttempt(func(r *http.Request, _ AttemptInfo) error { r.Header["x-IDEMPOTENCY-key"] = nil; return nil }))
	if !errors.Is(err, ErrReservedHeader) || calls.Load() != 6 {
		t.Fatalf("hook bypass: %d %v", calls.Load(), err)
	}
}

func TestRetryBackoffContextError(t *testing.T) {
	for _, test := range []struct {
		name          string
		want          error
		kind          ErrorKind
		transportErr  error
		attemptStatus int
		attemptKind   ErrorKind
	}{
		{name: "canceled", want: context.Canceled, kind: KindCanceled, attemptStatus: http.StatusServiceUnavailable},
		{name: "deadline", want: context.DeadlineExceeded, kind: KindTimeout, attemptStatus: http.StatusServiceUnavailable},
		{name: "canceled after transport failure", want: context.Canceled, kind: KindCanceled, transportErr: syscall.ECONNRESET, attemptKind: KindTransport},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				cfg := DefaultConfig()
				cfg.Timeout = 20 * time.Second
				policy := DefaultRetryPolicy()
				policy.Enabled = true
				policy.InitialInterval = 2 * time.Second
				policy.Jitter = false
				calls := 0
				c := clientFor(t, cfg, WithRetryPolicy(policy), WithRetryHook(func(_ context.Context, e RetryEvent) {
					if e.Phase != RetryScheduled {
						t.Errorf("unexpected retry phase: %s", e.Phase)
						return
					}
					if errors.Is(test.want, context.Canceled) {
						time.AfterFunc(time.Second, cancel)
					} else {
						// Consume part of the outer budget after delay planning so
						// the deadline expires while waiting, not during planning.
						time.Sleep(9 * time.Second)
					}
				}), WithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
					calls++
					if test.transportErr != nil {
						return nil, test.transportErr
					}
					return &http.Response{StatusCode: test.attemptStatus, Body: http.NoBody}, nil
				})))
				req, err := c.NewRequest(ctx, http.MethodGet, "https://example.test/")
				if err != nil {
					t.Fatal(err)
				}
				meta, err := c.DoJSON(req, nil)
				if !errors.Is(err, test.want) || errors.Is(err, ErrRetryExhausted) || calls != 1 {
					t.Fatalf("calls = %d, error = %v, want %v without exhaustion", calls, err, test.want)
				}
				if test.transportErr != nil && !errors.Is(err, test.transportErr) {
					t.Fatalf("prior transport failure %v missing from error chain: %v", test.transportErr, err)
				}
				failure, ok := errors.AsType[*Error](err)
				if !ok || failure.Kind() != test.kind || meta.StatusCode != test.attemptStatus || meta.Attempts != 1 {
					t.Fatalf("error classification or response metadata lost: %v, %v", err, meta)
				}
				if attempts := failure.Attempts(); len(attempts) != 1 || attempts[0].StatusCode != test.attemptStatus || attempts[0].Kind != test.attemptKind {
					t.Fatalf("prior attempt summary lost: %+v", attempts)
				}
			})
		})
	}
}

func TestCookieJarIsPrivateAndBorrowed(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "fixture", Secure: true})
			http.Redirect(w, r, "/read", http.StatusFound)
			return
		}
		if k, e := r.Cookie("session"); e == nil {
			_, _ = io.WriteString(w, k.Value)
		}
	}))
	defer s.Close()
	a, _ := cookiejar.New(nil)
	b, _ := cookiejar.New(nil)
	cfg := tlsConfigFor(s)
	c := clientFor(t, cfg, WithCookieJar(a))
	other := clientFor(t, cfg, WithCookieJar(b))
	read := func(c *Client, target string) string {
		r, e := c.NewRequest(t.Context(), http.MethodGet, target)
		if e != nil {
			t.Fatal(e)
		}
		str, _, e := c.DoText(r)
		if e != nil {
			t.Fatal(e)
		}
		return str
	}
	if read(c, "login") != "fixture" || read(other, "read") != "" {
		t.Fatal("cookie isolation or same-origin redirect failed")
	}
	if e := c.Shutdown(t.Context()); e != nil {
		t.Fatal(e)
	}
	u, _ := url.Parse(s.URL)
	if len(a.Cookies(u)) != 1 {
		t.Fatal("jar ownership changed")
	}
}

func TestMultipartAndAtomicDownload(t *testing.T) {
	var targetHits atomic.Int32
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/upload":
			mr, e := r.MultipartReader()
			if e != nil {
				t.Error(e)
				w.WriteHeader(400)
				return
			}
			first, e := mr.NextPart()
			if e != nil {
				t.Error(e)
				w.WriteHeader(400)
				return
			}
			b, _ := io.ReadAll(first)
			if first.FormName() != "mode" || string(b) != "append" {
				t.Errorf("bad multipart field: %q", b)
			}
			f, e := mr.NextPart()
			if e != nil {
				t.Error(e)
				w.WriteHeader(400)
				return
			}
			b, _ = io.ReadAll(f)
			if f.FileName() != "test.csv" || string(b) != "abc" || f.Header.Get("Content-Type") != "text/csv" {
				t.Errorf("bad multipart file: %q", b)
			}
			w.WriteHeader(204)
		case "/fail":
			w.WriteHeader(206)
			_, _ = io.WriteString(w, "partial")
		default:
			targetHits.Add(1)
			_, _ = io.WriteString(w, "abc")
		}
	}))
	defer s.Close()
	c := clientFor(t, tlsConfigFor(s))
	var opens, progress atomic.Int32
	r, e := c.NewRequest(t.Context(), http.MethodPost, "upload", WithBody(Multipart(MultipartSpec{Fields: url.Values{"mode": {"append"}}, Files: []FilePart{{Field: "file", Filename: "test.csv", ContentType: "text/csv", Size: 3, Open: func(context.Context) (io.ReadCloser, error) {
		opens.Add(1)
		return io.NopCloser(strings.NewReader("abc")), nil
	}}}, Progress: func(context.Context, Progress) error { progress.Add(1); return nil }})))
	if e != nil || opens.Load() != 0 || r.ContentLength <= 3 {
		t.Fatalf("multipart construction: %v %d", e, opens.Load())
	}
	if _, e := c.DoJSON(r, nil); e != nil || opens.Load() != 1 || progress.Load() != 1 {
		t.Fatalf("multipart %v, %d, %d", e, opens.Load(), progress.Load())
	}
	path := filepath.Join(t.TempDir(), "result")
	request := func(p string) *http.Request {
		r, e := c.NewRequest(t.Context(), http.MethodGet, p)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	var out bytes.Buffer
	if _, e := c.Download(request("fail"), &out, DownloadOptions{}); e == nil || out.Len() != 0 {
		t.Fatalf("partial content accepted: %v %q", e, out.String())
	}
	if _, e := c.DownloadFile(request("download"), path, DownloadOptions{}); e != nil {
		t.Fatal(e)
	}
	if _, e := c.DownloadFile(request("download"), path, DownloadOptions{}); !errors.Is(e, os.ErrExist) {
		t.Fatalf("overwrite: %v", e)
	}
	if p, e := os.ReadFile(path); e != nil || string(p) != "abc" {
		t.Fatalf("file: %q %v", p, e)
	}
	if list, e := os.ReadDir(filepath.Dir(path)); e != nil || len(list) != 1 {
		t.Fatalf("temporary file leak: %v %v", list, e)
	}
	if name, e := SuggestedFilename(http.Header{"Content-Disposition": {`attachment; filename*=UTF-8''caf%C3%A9.txt`}}); e != nil || name != "café.txt" {
		t.Fatalf("filename: %q %v", name, e)
	}
	if _, e := SuggestedFilename(http.Header{"Content-Disposition": {`attachment; filename="../secret"`}}); e == nil {
		t.Fatal("unsafe filename accepted")
	}
}

func TestSSEReconnectAndStop(t *testing.T) {
	var hits atomic.Int32
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "text/event-stream" {
			t.Error("missing SSE accept")
		}
		switch hits.Add(1) {
		case 1:
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = io.WriteString(w, "\uFEFF: heartbeat\r\nid: cursor\revent: sample\rdata: a\ndata: b\n\nignored")
		case 2:
			if r.Header.Get("Last-Event-ID") != "cursor" {
				t.Error("last event ID missing")
			}
			w.WriteHeader(204)
		}
	}))
	defer s.Close()
	c := clientFor(t, tlsConfigFor(s))
	r, _ := c.NewRequest(t.Context(), http.MethodGet, "events")
	o := DefaultSSEOptions()
	o.MaxReconnects = 2
	o.ReconnectDelay = time.Millisecond
	var events []Event
	if e := c.ReceiveSSE(r, o, func(_ context.Context, e Event) error { events = append(events, e); return nil }); e != nil || !reflect.DeepEqual(events, []Event{{"sample", "cursor", "a\nb"}}) || hits.Load() != 2 {
		t.Fatalf("events %v, hits %d, err %v", events, hits.Load(), e)
	}
}

func TestSSEParserErrorEndsStream(t *testing.T) {
	c := clientFor(t, DefaultConfig(), WithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
			Body: io.NopCloser(strings.NewReader("data: line over limit\n\ndata: ok\n\n"))}, nil
	})))
	req, err := c.NewRequest(t.Context(), http.MethodGet, "https://events.test/")
	if err != nil {
		t.Fatal(err)
	}
	cfg := DefaultSSEOptions()
	cfg.ParserLimits.MaxLineBytes = 10
	s, err := c.OpenSSE(req, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	_, firstErr := s.Next()
	if !errors.Is(firstErr, ErrResponseTooLarge) {
		t.Fatalf("first Next error = %v", firstErr)
	}
	if event, err := s.Next(); err != firstErr || event != (Event{}) { //nolint:errorlint // Next guarantees the same error instance.
		t.Fatalf("terminal Next = %+v, %v", event, err)
	}
}

func TestSSEClosesResponseOnCallbackPanic(t *testing.T) {
	for _, phase := range []string{"parser factory", "event callback"} {
		t.Run(phase, func(t *testing.T) {
			var closed atomic.Int32
			c := clientFor(t, DefaultConfig(), WithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
				body := &closeRecorder{Reader: strings.NewReader("data: hello\n\n"), closed: &closed}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body}, nil
			})))
			req, err := c.NewRequest(t.Context(), http.MethodGet, "https://events.test/")
			if err != nil {
				t.Fatal(err)
			}
			cfg := DefaultSSEOptions()
			if phase == "parser factory" {
				cfg.ParserFactory = func(io.Reader, SSEState, SSEParserLimits) (SSEParser, error) { panic(phase) }
			}
			func() {
				defer func() {
					if got := recover(); got != phase {
						t.Fatalf("panic = %v, want %s", got, phase)
					}
				}()
				_ = c.ReceiveSSE(req, cfg, func(context.Context, Event) error { panic(phase) })
			}()
			if n := closed.Load(); n != 1 {
				t.Fatalf("response closed %d times", n)
			}
		})
	}
}

type closeRecorder struct {
	io.Reader
	closed *atomic.Int32
}

func (b *closeRecorder) Close() error {
	b.closed.Add(1)
	return nil
}

func TestMultipartEarlyResponseStopsFactoryAndPreservesBody(t *testing.T) {
	const response = "upload response"
	for _, tt := range []struct {
		name   string
		size   int64
		status int
		http2  bool
	}{
		{"rejected chunked", -1, http.StatusRequestEntityTooLarge, false},
		{"rejected content length", 1024, http.StatusRequestEntityTooLarge, false},
		{"accepted chunked", -1, http.StatusAccepted, false},
		{"accepted content length", 1024, http.StatusAccepted, false},
		{"accepted HTTP/2", -1, http.StatusAccepted, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			started, stopped := make(chan struct{}), make(chan struct{})
			s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				controller := http.NewResponseController(w)
				if r.ProtoMajor == 1 {
					if err := controller.EnableFullDuplex(); err != nil {
						t.Error(err)
						return
					}
				}
				select {
				case <-started:
				case <-ctx.Done():
					return
				}
				w.Header().Set("Content-Length", strconv.Itoa(len(response)))
				w.WriteHeader(tt.status)
				if err := controller.Flush(); err != nil {
					t.Error(err)
					return
				}
				// Deliver the body only after the factory has stopped.
				select {
				case <-stopped:
				case <-ctx.Done():
					return
				}
				if _, err := io.WriteString(w, response); err != nil {
					t.Error(err)
				}
			}))
			cfg := DefaultConfig()
			if tt.http2 {
				s.EnableHTTP2 = true
				s.StartTLS()
				cfg = tlsConfigFor(s)
			} else {
				s.Start()
				cfg.BaseURL = s.URL + "/"
				cfg.Target.RequireHTTPS = false
				cfg.Transport.HTTP2 = false
			}
			defer s.Close()
			defer cancel()
			c := clientFor(t, cfg)
			req, err := c.NewRequest(ctx, http.MethodPost, "/", WithBody(Multipart(MultipartSpec{Files: []FilePart{{
				Field: "file", Filename: "file.txt", Size: tt.size,
				Open: func(ctx context.Context) (io.ReadCloser, error) {
					close(started)
					<-ctx.Done()
					close(stopped)
					return nil, ctx.Err()
				},
			}}})))
			if err != nil {
				t.Fatal(err)
			}
			text, meta, err := c.DoText(req)
			if ctx.Err() != nil || meta.StatusCode != tt.status {
				t.Fatalf("want status %d before timeout, got %d, err %v, context %v", tt.status, meta.StatusCode, err, ctx.Err())
			}
			if usedHTTP2 := meta.Protocol == "HTTP/2.0"; usedHTTP2 != tt.http2 {
				t.Fatalf("unexpected response protocol %q", meta.Protocol)
			}
			if tt.status == http.StatusAccepted {
				if err != nil || text != response {
					t.Fatalf("accepted response = %q, %v", text, err)
				}
				return
			}
			status, ok := errors.AsType[*Error](err)
			if !ok || status.Kind() != KindHTTPStatus {
				t.Fatalf("rejected response error = %v", err)
			}
			if got, truncated := status.Preview(); string(got) != response || truncated || status.Unwrap() != nil {
				t.Fatalf("status preview = %q, truncated = %v, cause = %v", got, truncated, status.Unwrap())
			}
		})
	}
}

func TestMultipartFinalResponseBeforeFirstRead(t *testing.T) {
	const payload = "upload response"
	for _, tt := range []struct {
		name   string
		size   int64
		status int
	}{
		{"accepted chunked", -1, http.StatusAccepted},
		{"accepted content length", 1, http.StatusAccepted},
		{"rejected content length", 1, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			allowUpload, allowResponseBody := make(chan struct{}), make(chan struct{})
			connClosed := make(chan struct{})
			markClosed := sync.OnceFunc(func() { close(connClosed) })
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				// Control the wire response so the server does not add Connection: close
				// when it sends a final status without 100 Continue.
				conn, rw, err := http.NewResponseController(w).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer checkBodyClose(t, conn)
				if _, err := fmt.Fprintf(rw, "HTTP/1.1 %d %s\r\nContent-Length: %d\r\n\r\n", tt.status, http.StatusText(tt.status), len(payload)); err != nil {
					t.Error(err)
					return
				}
				if err := rw.Flush(); err != nil {
					t.Error(err)
					return
				}
				select {
				case <-ctx.Done():
					return
				case <-allowResponseBody:
				}
				if _, err := io.WriteString(rw, payload); err != nil {
					t.Error(err)
					return
				}
				// The client may have already closed in the negative control.
				_ = rw.Flush()
			}))
			defer s.Close()
			defer cancel()
			cfg := DefaultConfig()
			cfg.BaseURL, cfg.Target.RequireHTTPS, cfg.Transport.HTTP2 = s.URL+"/", false, false
			c := clientFor(t, cfg, WithDialContext(func(ctx context.Context, network, address string) (net.Conn, error) {
				conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
				if err != nil {
					return nil, err
				}
				return closeNotifyingConn{Conn: conn, notify: markClosed}, nil
			}), WithAfterHeaders(func(ctx context.Context, _ AttemptResult) error {
				close(allowUpload)
				// Give the request writer a chance to abort the connection
				// before the server sends the response body.
				timer := time.NewTimer(100 * time.Millisecond)
				defer timer.Stop()
				select {
				case <-connClosed:
				case <-timer.C:
				case <-ctx.Done():
					return ctx.Err()
				}
				close(allowResponseBody)
				return nil
			}))
			requestCtx := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{Wait100Continue: func() {
				select {
				case <-allowUpload:
				case <-ctx.Done():
				}
			}})
			var opened atomic.Bool
			spec := MultipartSpec{Files: []FilePart{{Field: "file", Filename: "file.txt", Size: tt.size,
				Open: func(context.Context) (io.ReadCloser, error) {
					opened.Store(true)
					return io.NopCloser(strings.NewReader("x")), nil
				},
			}}}
			req, err := c.NewRequest(requestCtx, http.MethodPost, "/", WithBody(Multipart(spec)), WithHeaders(http.Header{"Expect": {"100-continue"}}))
			if err != nil {
				t.Fatal(err)
			}
			text, meta, err := c.DoText(req)
			if opened.Load() || meta.StatusCode != tt.status {
				t.Fatalf("status=%d, want %d, factory opened=%v, error=%v", meta.StatusCode, tt.status, opened.Load(), err)
			}
			if tt.status == http.StatusAccepted {
				if text != payload || err != nil {
					t.Fatalf("accepted response = %q, %v", text, err)
				}
				return
			}
			statusErr, ok := errors.AsType[*Error](err)
			if !ok || statusErr.Kind() != KindHTTPStatus || statusErr.Unwrap() != nil {
				t.Fatalf("rejected response = %v", err)
			}
			if preview, truncated := statusErr.Preview(); string(preview) != payload || truncated {
				t.Fatalf("rejection preview = %q, truncated=%v", preview, truncated)
			}
		})
	}
}

type closeNotifyingConn struct {
	net.Conn
	notify func()
}

func (c closeNotifyingConn) Close() error {
	defer c.notify()
	return c.Conn.Close()
}

func TestCompleteMultipartKeepsConnectionReusable(t *testing.T) {
	const content = "hello"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			parts, err := r.MultipartReader()
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			part, err := parts.NextPart()
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			got, readErr := io.ReadAll(part)
			_, endErr := parts.NextPart()
			if string(got) != content || readErr != nil || !errors.Is(endErr, io.EOF) {
				t.Errorf("complete upload: contents %q, read error %v, final boundary error %v", got, readErr, endErr)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		if _, err := io.WriteString(w, "ok"); err != nil {
			t.Error(err)
		}
	}))
	defer s.Close()
	for _, size := range []int64{-1, int64(len(content))} {
		cfg := DefaultConfig()
		cfg.BaseURL, cfg.Target.RequireHTTPS = s.URL+"/", false
		c := clientFor(t, cfg)
		spec := MultipartSpec{Files: []FilePart{{Field: "file", Filename: "file.txt", Size: size, Reader: strings.NewReader(content)}}}
		req, err := c.NewRequest(t.Context(), http.MethodPost, "/", WithBody(Multipart(spec)))
		if err != nil {
			t.Fatal(err)
		}
		if got, _, err := c.DoText(req); got != "ok" || err != nil {
			t.Fatalf("upload with size %d = %q, %v", size, got, err)
		}
		var reused atomic.Bool
		ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
			reused.Store(info.Reused)
		}})
		get, err := c.NewRequest(ctx, http.MethodGet, "/")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := c.DoText(get); err != nil || !reused.Load() {
			t.Fatalf("after upload with size %d: reused=%v, err=%v", size, reused.Load(), err)
		}
	}
}

func TestMultipartCallbackEOFIsAnUploadError(t *testing.T) {
	for _, tt := range []struct {
		name                 string
		size                 int64
		openErr, progressErr error
	}{
		{"factory wrapped EOF", -1, fmt.Errorf("incomplete source: %w", io.EOF), nil},
		{"factory bare EOF", 5, io.EOF, nil},
		{"progress wrapped EOF", 5, nil, fmt.Errorf("stop upload: %w", io.EOF)},
		{"progress bare EOF", -1, nil, io.EOF},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := clientFor(t, DefaultConfig(), WithRoundTripper(roundTripFunc(func(r *http.Request) (*http.Response, error) {
				_, readErr := io.Copy(io.Discard, r.Body)
				if err := errors.Join(readErr, r.Body.Close()); err != nil {
					return nil, err
				}
				return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
			})))
			spec := MultipartSpec{
				Files: []FilePart{{Field: "file", Filename: "file.txt", Size: tt.size, Open: func(context.Context) (io.ReadCloser, error) {
					if tt.openErr != nil {
						return nil, tt.openErr
					}
					return io.NopCloser(strings.NewReader("hello")), nil
				}}},
				Progress: func(context.Context, Progress) error { return tt.progressErr },
			}
			req, err := c.NewRequest(t.Context(), http.MethodPost, "https://fixture.test/", WithBody(Multipart(spec)))
			if err != nil {
				t.Fatal(err)
			}
			wantErr := tt.openErr
			if wantErr == nil {
				wantErr = tt.progressErr
			}
			meta, err := c.DoJSON(req, nil)
			if !errors.Is(err, wantErr) || meta.StatusCode != 0 {
				t.Fatalf("status=%d, err=%v, want original callback error %v", meta.StatusCode, err, wantErr)
			}
		})
	}
}

func TestClosingMultipartCancelsPartFactory(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	body, err := prepareMultipart(MultipartSpec{Files: []FilePart{{
		Field: "file", Filename: "file.txt", Size: -1,
		Open: func(ctx context.Context) (io.ReadCloser, error) {
			close(started)
			<-ctx.Done()
			close(canceled)
			return nil, ctx.Err()
		},
	}}}, DefaultConfig().Limits)
	if err != nil {
		t.Fatal(err)
	}
	r, err := body.open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(io.Discard, r)
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("part factory never started")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("closing upload did not cancel its part factory")
	}
	if ctx.Err() != nil {
		t.Fatal("upload only stopped after the caller context expired")
	}
	<-done
}

func TestSSEReconnectUsesCompletedCursor(t *testing.T) {
	for _, tt := range []struct {
		name, suffix, cursor string
	}{
		{"partial event", "id: 2\ndata: incomplete\n", "1"},
		{"id-only block", "id: 2\n\n", "2"},
		{"reset", "id:\n\n", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls int
			c := clientFor(t, DefaultConfig(), WithRoundTripper(roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					if got := r.Header.Get("Last-Event-ID"); got != "initial" {
						t.Errorf("initial cursor = %q", got)
					}
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("id: 1\ndata: complete\n\n" + tt.suffix))}, nil
				}
				if got := r.Header.Get("Last-Event-ID"); got != tt.cursor {
					t.Errorf("reconnect cursor = %q, want %q", got, tt.cursor)
				}
				return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
			})))
			r, err := c.NewRequest(t.Context(), http.MethodGet, "https://fixture.test", WithHeaders(http.Header{"Last-Event-ID": {"initial"}}))
			if err != nil {
				t.Fatal(err)
			}
			o := DefaultSSEOptions()
			o.MaxReconnects, o.ReconnectDelay = 1, time.Millisecond
			var ids []string
			err = c.ReceiveSSE(r, o, func(_ context.Context, e Event) error { ids = append(ids, e.ID); return nil })
			if err != nil || calls != 2 || !reflect.DeepEqual(ids, []string{"1"}) {
				t.Fatalf("connections = %d, delivered = %v, err = %v", calls, ids, err)
			}
		})
	}
}

func TestSSEStopsBufferedDelivery(t *testing.T) {
	c := clientFor(t, DefaultConfig(), WithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: first\n\ndata: second\n\ndata: third\n\n"))}, nil
	})))
	request := func(ctx context.Context) *http.Request {
		t.Helper()
		r, err := c.NewRequest(ctx, http.MethodGet, "https://fixture.test")
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	t.Run("canceled in callback", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls int
		err := c.ReceiveSSE(request(ctx), DefaultSSEOptions(), func(context.Context, Event) error {
			calls++
			cancel()
			return nil
		})
		if calls != 1 || !errors.Is(err, context.Canceled) {
			t.Fatalf("callbacks = %d, err = %v", calls, err)
		}
	})
	t.Run("closed stream", func(t *testing.T) {
		s, err := c.OpenSSE(request(t.Context()), DefaultSSEOptions())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := s.Close(); err != nil {
				t.Error(err)
			}
		})
		if e, err := s.Next(); err != nil || e.Data != "first" {
			t.Fatalf("first event = %v, err = %v", e, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Next(); !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("Next after Close = %v", err)
		}
	})
}

type onCloseReader struct {
	io.Reader
	close func() error
}

func (r onCloseReader) Close() error { return r.close() }

type terminalReader struct{ err error }

func (r terminalReader) Read([]byte) (int, error) { return 0, r.err }

func TestReceiveSSETerminalErrors(t *testing.T) {
	closeErr := errors.New("fixture close failure")
	readErr := errors.New("fixture read failure")
	for _, tt := range []struct {
		name               string
		readErr, closeErr  error
		wantFirst, wantAlt error
		connections        int
	}{
		{"EOF with close failure", io.EOF, closeErr, io.EOF, closeErr, 1},
		{"read reset with close failure", syscall.ECONNRESET, closeErr, syscall.ECONNRESET, closeErr, 1},
		{"wrapped clean EOF", fmt.Errorf("fixture: %w", io.EOF), nil, nil, nil, 2},
		{"EOF with another cause", errors.Join(io.EOF, readErr), nil, io.EOF, readErr, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var connections, closes int
			transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
				connections++
				if connections > 1 {
					return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
				}
				body := onCloseReader{terminalReader{tt.readErr}, func() error {
					closes++
					return tt.closeErr
				}}
				headers := http.Header{"Content-Type": {"text/event-stream"}}
				return &http.Response{StatusCode: http.StatusOK, Header: headers, Body: body}, nil
			})
			c := clientFor(t, DefaultConfig(), WithRoundTripper(transport))
			req, err := c.NewRequest(t.Context(), http.MethodGet, "https://fixture.test/events")
			if err != nil {
				t.Fatal(err)
			}
			cfg := DefaultSSEOptions()
			cfg.MaxReconnects, cfg.ReconnectDelay = 1, time.Millisecond
			err = c.ReceiveSSE(req, cfg, func(context.Context, Event) error {
				t.Error("unexpected event")
				return nil
			})
			if !errors.Is(err, tt.wantFirst) || tt.wantAlt != nil && !errors.Is(err, tt.wantAlt) {
				t.Fatalf("ReceiveSSE error = %v, want causes %v and %v", err, tt.wantFirst, tt.wantAlt)
			}
			if connections != tt.connections || closes != 1 {
				t.Fatalf("connections = %d, want %d, closes = %d, want 1", connections, tt.connections, closes)
			}
		})
	}
}

func TestDownloadFileClosesResponseBeforePublishing(t *testing.T) {
	closeFailure := errors.New("fixture close failure")
	for _, tt := range []struct {
		name    string
		replace bool
		cancel  bool
		want    error
	}{
		{"new destination", false, false, closeFailure},
		{"replace existing", true, false, closeFailure},
		{"canceled during close", false, true, context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var closes atomic.Int32
			c := clientFor(t, DefaultConfig(), WithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
				body := onCloseReader{strings.NewReader("new"), func() error {
					closes.Add(1)
					if tt.cancel {
						cancel()
						return nil
					}
					return closeFailure
				}}
				return &http.Response{StatusCode: 200, Body: body}, nil
			})))
			dir := t.TempDir()
			path := filepath.Join(dir, "result")
			if tt.replace {
				if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			r, err := c.NewRequest(ctx, http.MethodGet, "https://fixture.test")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.DownloadFile(r, path, DownloadOptions{Replace: tt.replace}); !errors.Is(err, tt.want) || closes.Load() != 1 {
				t.Fatalf("DownloadFile error = %v, close calls = %d", err, closes.Load())
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if tt.replace {
				if contents, err := os.ReadFile(path); len(entries) != 1 || err != nil || string(contents) != "old" {
					t.Fatalf("destination = %q, dir = %v, err = %v", contents, entries, err)
				}
			} else if len(entries) != 0 {
				t.Fatalf("unexpected output or temporary file: %v", entries)
			}
		})
	}
}

// A local HTTP/1.1 peer closes the reused connection after receiving the
// first POST, before it writes response headers. This exercises transport
// recovery, not the Toolkit retry policy or a remote target.
func TestHTTP1NativeRecoveryIsNotAnApplicationRetry(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		keyed      bool
		wantPosts  int32
	}{
		{"no key", "", false, 1},
		{"key only", "", true, 2},
		{"body only", "payload", false, 1},
		{"key with body", "payload", true, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var posts atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					_, _ = io.WriteString(w, "warm")
					return
				}
				count := posts.Add(1)
				body, err := io.ReadAll(r.Body)
				if err != nil || string(body) != tt.body {
					t.Errorf("POST body = %q, err = %v", body, err)
				}
				if count == 1 {
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					_ = conn.Close()
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer s.Close()
			cfg := DefaultConfig()
			cfg.BaseURL = s.URL + "/"
			cfg.Target.RequireHTTPS = false
			cfg.Transport.HTTP2 = false
			var attempts atomic.Int32
			c := clientFor(t, cfg, WithObserver(func(_ context.Context, e Observation) {
				if e.Phase == ObserveAttemptStart && e.Method == http.MethodPost {
					attempts.Add(1)
				}
			}))
			r, _ := c.NewRequest(t.Context(), http.MethodGet, "/")
			if _, _, err := c.DoText(r); err != nil {
				t.Fatal(err)
			}
			var requestOptions []RequestOption
			if tt.body != "" {
				requestOptions = append(requestOptions, WithBody(Text(tt.body)))
			}
			r, err := c.NewRequest(t.Context(), http.MethodPost, "/", requestOptions...)
			if err != nil {
				t.Fatal(err)
			}
			var opts []CallOption
			if tt.keyed {
				opts = append(opts, WithIdempotencyKey("fixture-operation"))
			}
			meta, err := c.DoJSON(r, nil, opts...)
			if (err == nil) != (tt.wantPosts == 2) || posts.Load() != tt.wantPosts ||
				attempts.Load() != 1 || meta.Attempts != 1 || meta.RetryCount != 0 {
				t.Fatalf("posts = %d, observer attempts = %d, attempts = %d, retries = %d, err = %v",
					posts.Load(), attempts.Load(), meta.Attempts, meta.RetryCount, err)
			}
		})
	}
}

func TestPOSTApplicationRetryServerArrivals(t *testing.T) {
	for _, tt := range []struct {
		name           string
		body           string
		keyed, enabled bool
		wantPosts      int32
	}{
		{"disabled without key", "", false, false, 1},
		{"disabled with key", "", true, false, 1},
		{"disabled body without key", "payload", false, false, 1},
		{"disabled body with key", "payload", true, false, 1},
		{"enabled without key", "", false, true, 1},
		{"enabled with key", "", true, true, 2},
		{"enabled body without key", "payload", false, true, 1},
		{"enabled body with key", "payload", true, true, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var posts atomic.Int32
			var key string
			var callOptions []CallOption
			if tt.keyed {
				key = "fixture-operation"
				callOptions = append(callOptions, WithIdempotencyKey(key))
			}
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil || string(body) != tt.body || r.Method != http.MethodPost || r.Header.Get("Idempotency-Key") != key {
					t.Errorf("unexpected POST: method = %s, key = %q, body = %q, err = %v", r.Method, r.Header.Get("Idempotency-Key"), body, err)
				}
				if posts.Add(1) == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer s.Close()
			cfg := DefaultConfig()
			cfg.BaseURL = s.URL + "/"
			cfg.Target.RequireHTTPS = false
			cfg.Retry.Enabled = tt.enabled
			cfg.Retry.AllowKeyedNonIdempotent = true
			cfg.Retry.Delay = func(context.Context, AttemptResult) (time.Duration, error) { return 0, nil }
			c := clientFor(t, cfg)
			var requestOptions []RequestOption
			if tt.body != "" {
				requestOptions = append(requestOptions, WithBody(Text(tt.body)))
			}
			req, err := c.NewRequest(t.Context(), http.MethodPost, "/", requestOptions...)
			if err != nil {
				t.Fatal(err)
			}
			meta, err := c.DoJSON(req, nil, callOptions...)
			if tt.wantPosts == 1 {
				statusErr, ok := errors.AsType[*Error](err)
				if !ok || statusErr.Kind() != KindHTTPStatus || meta.StatusCode != http.StatusServiceUnavailable {
					t.Fatalf("want final 503, got %v, %v", meta, err)
				}
			} else if err != nil || meta.StatusCode != http.StatusNoContent {
				t.Fatalf("want final 204, got %v, %v", meta, err)
			}
			if posts.Load() != tt.wantPosts || meta.Attempts != int(tt.wantPosts) || meta.RetryCount != int(tt.wantPosts)-1 {
				t.Fatalf("posts = %d, attempts = %d, retries = %d", posts.Load(), meta.Attempts, meta.RetryCount)
			}
		})
	}
}

func TestRetryAfterParsing(t *testing.T) {
	policy := DefaultRetryPolicy()
	policy.Enabled = true
	policy.Jitter = false
	policy.InitialInterval = time.Millisecond
	policy.MaxInterval = 10 * time.Second
	delay := func(v string) (time.Duration, error) {
		meta := ResponseMeta{headers: http.Header{"Retry-After": {v}}}
		return retryDelay(policy, t.Context(), AttemptResult{Attempt: AttemptInfo{Number: 1}, Meta: meta})
	}
	if d, err := delay("2"); err != nil || d != 2*time.Second {
		t.Fatalf("delta-seconds: %v %v", d, err)
	}
	if d, err := delay(time.Now().Add(4 * time.Second).UTC().Format(http.TimeFormat)); err != nil || d < time.Second || d > 5*time.Second {
		t.Fatalf("HTTP-date: %v %v", d, err)
	}
	for _, bad := range []string{"", "soon", "-1", "+3", "1.5", "1_0"} {
		if d, err := delay(bad); err != nil || d != time.Millisecond {
			t.Fatalf("malformed %q must keep the local delay: %v %v", bad, d, err)
		}
	}
	for _, big := range []string{"11", "18446744073709551615", "18446744073709551616", "99999999999999999999999999"} {
		if _, err := delay(big); !errors.Is(err, ErrRetryExhausted) {
			t.Fatalf("%q must exceed the retry budget: %v", big, err)
		}
	}
}

func TestOversizedRetryAfterDoesNotRetry(t *testing.T) {
	policy := DefaultRetryPolicy()
	policy.Enabled = true
	policy.InitialInterval = time.Millisecond
	policy.MaxAttempts = 3
	var calls atomic.Int32
	c := clientFor(t, DefaultConfig(), WithRetryPolicy(policy), WithRoundTripper(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		h := http.Header{"Retry-After": {"99999999999999999999999999"}}
		return &http.Response{StatusCode: 503, Header: h, Body: io.NopCloser(strings.NewReader("busy"))}, nil
	})))
	req, err := c.NewRequest(t.Context(), http.MethodGet, "https://example.test/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.DoJSON(req, nil); !errors.Is(err, ErrRetryExhausted) || calls.Load() != 1 {
		t.Fatalf("oversized Retry-After: %d calls, %v", calls.Load(), err)
	}
}

type resetAfterBody struct {
	r io.Reader
}

func (b *resetAfterBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err == io.EOF {
		return n, &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
	}
	return n, err
}
func (b *resetAfterBody) Close() error { return nil }

func TestSSEReconnectsAfterConnectionReset(t *testing.T) {
	var cursors []string
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		cursors = append(cursors, r.Header.Get("Last-Event-ID"))
		body := io.NopCloser(strings.NewReader("id: 8\ndata: two\n\n"))
		if len(cursors) == 1 {
			body = &resetAfterBody{strings.NewReader("id: 7\ndata: one\n\n")}
		}
		h := http.Header{"Content-Type": {"text/event-stream"}}
		return &http.Response{StatusCode: 200, Header: h, Body: body}, nil
	})
	cfg := DefaultSSEOptions()
	cfg.MaxReconnects = 1
	cfg.ReconnectDelay, cfg.MaxReconnectDelay = time.Millisecond, time.Millisecond
	c := clientFor(t, DefaultConfig(), WithRoundTripper(rt))
	req, err := c.NewRequest(t.Context(), http.MethodGet, "https://example.test/events")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	err = c.ReceiveSSE(req, cfg, func(_ context.Context, e Event) error { got = append(got, e.ID+":"+e.Data); return nil })
	if err != nil || !reflect.DeepEqual(got, []string{"7:one", "8:two"}) || !reflect.DeepEqual(cursors, []string{"", "7"}) {
		t.Fatalf("reset reconnect: events=%v cursors=%q err=%v", got, cursors, err)
	}
}

func TestSSEResetDoesNotReconnectWithoutBudgetOrAfterCallbackError(t *testing.T) {
	var calls atomic.Int32
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		h := http.Header{"Content-Type": {"text/event-stream"}}
		return &http.Response{StatusCode: 200, Header: h, Body: &resetAfterBody{strings.NewReader("data: x\n\n")}}, nil
	})
	cfg := DefaultSSEOptions()
	cfg.ReconnectDelay, cfg.MaxReconnectDelay = time.Millisecond, time.Millisecond
	c := clientFor(t, DefaultConfig(), WithRoundTripper(rt))
	req, _ := c.NewRequest(t.Context(), http.MethodGet, "https://example.test/events")
	if err := c.ReceiveSSE(req, cfg, func(context.Context, Event) error { return nil }); !errors.Is(err, syscall.ECONNRESET) || calls.Load() != 1 {
		t.Fatalf("no budget: %d %v", calls.Load(), err)
	}
	calls.Store(0)
	cfg.MaxReconnects = 3
	boom := errors.New("callback failed")
	if err := c.ReceiveSSE(req, cfg, func(context.Context, Event) error { return boom }); !errors.Is(err, boom) || calls.Load() != 1 {
		t.Fatalf("callback error: %d %v", calls.Load(), err)
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) / 2, nil }

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func TestDownloadObservationMatchesWriterAndProgressFailures(t *testing.T) {
	progressErr := errors.New("progress failed")
	tests := []struct {
		name     string
		dst      io.Writer
		progress ProgressFunc
		want     error
	}{
		{"short write", shortWriter{}, nil, io.ErrShortWrite},
		{"writer error", failingWriter{errors.New("disk full")}, nil, nil},
		{"progress error", io.Discard, func(context.Context, Progress) error { return progressErr }, progressErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var done []Observation
			rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Header: http.Header{}, ContentLength: 4, Body: io.NopCloser(strings.NewReader("data"))}, nil
			})
			c := clientFor(t, DefaultConfig(), WithRoundTripper(rt), WithObserver(func(_ context.Context, o Observation) {
				if o.Phase == ObserveCallDone {
					done = append(done, o)
				}
			}))
			req, _ := c.NewRequest(t.Context(), http.MethodGet, "https://example.test/file")
			_, err := c.Download(req, tt.dst, DownloadOptions{Progress: tt.progress})
			if err == nil {
				t.Fatal("expected download error")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Fatalf("error chain lost %v: %v", tt.want, err)
			}
			var ce *Error
			if !errors.As(err, &ce) {
				t.Fatalf("not a client error: %v", err)
			}
			if len(done) != 1 || done[0].Kind == "" || done[0].Kind != ce.Kind() {
				t.Fatalf("call_done observations %+v do not match returned kind %q", done, ce.Kind())
			}
		})
	}
}

type traceKey struct{}

func TestAttemptMiddlewareDerivedContextReachesTransport(t *testing.T) {
	var seen context.Context
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		seen = r.Context()
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: http.NoBody}, nil
	})
	derive := func(f func(context.Context) (context.Context, context.CancelFunc)) Option {
		return WithAttemptMiddleware(func(next AttemptFunc) AttemptFunc {
			return func(r *http.Request, a AttemptInfo) (*http.Response, error) {
				ctx, cancel := f(r.Context())
				defer cancel()
				return next(r.WithContext(context.WithValue(ctx, traceKey{}, "trace-1")), a)
			}
		})
	}
	managed, cancelManaged := context.WithTimeout(t.Context(), time.Minute)
	defer cancelManaged()
	send := func(t *testing.T, opt Option) (deadline time.Time, hasDeadline bool, value any) {
		c := clientFor(t, DefaultConfig(), WithRoundTripper(rt), opt)
		req, _ := c.NewRequest(managed, http.MethodGet, "https://example.test/")
		if _, _, err := c.DoText(req); err != nil {
			t.Fatal(err)
		}
		deadline, hasDeadline = seen.Deadline()
		return deadline, hasDeadline, seen.Value(traceKey{})
	}
	managedDeadline, _ := managed.Deadline()
	t.Run("values propagate", func(t *testing.T) {
		d, ok, v := send(t, derive(func(c context.Context) (context.Context, context.CancelFunc) {
			return c, func() {}
		}))
		if v != "trace-1" || !ok || d.After(managedDeadline) {
			t.Fatalf("value=%v deadline=%v/%v", v, d, ok)
		}
	})
	t.Run("tighter deadline kept", func(t *testing.T) {
		d, ok, _ := send(t, derive(func(c context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(c, time.Second)
		}))
		if !ok || !d.Before(managedDeadline.Add(-30*time.Second)) {
			t.Fatalf("tighter deadline lost: %v", d)
		}
	})
	t.Run("deadline cannot be extended", func(t *testing.T) {
		d, ok, v := send(t, derive(func(c context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.WithoutCancel(c), time.Hour)
		}))
		if v != "trace-1" || !ok || d.After(managedDeadline) {
			t.Fatalf("deadline extended: %v (managed %v)", d, managedDeadline)
		}
	})
}

func TestAttemptMiddlewareCannotDetachManagedCancellation(t *testing.T) {
	started := make(chan struct{})
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	c := clientFor(t, DefaultConfig(), WithRoundTripper(rt), WithAttemptMiddleware(func(next AttemptFunc) AttemptFunc {
		return func(r *http.Request, a AttemptInfo) (*http.Response, error) {
			return next(r.WithContext(context.WithoutCancel(r.Context())), a)
		}
	}))
	ctx, cancel := context.WithCancel(t.Context())
	req, _ := c.NewRequest(ctx, http.MethodGet, "https://example.test/")
	errc := make(chan error, 1)
	go func() { _, _, err := c.DoText(req); errc <- err }()
	<-started
	cancel()
	select {
	case err := <-errc:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("middleware detached the managed cancellation")
	}
}
