package httpclient

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/iotest"
	"time"
)

func checkBodyClose(t *testing.T, body io.Closer) {
	t.Helper()
	if err := body.Close(); err != nil {
		t.Errorf("close response body: %v", err)
	}
}

func TestWrappedResponseEOF(t *testing.T) {
	readFailure := errors.New("response read failed")
	for _, tc := range []struct {
		name    string
		bodyErr error
		wantErr error
	}{
		{"wrapped EOF", fmt.Errorf("read complete: %w", io.EOF), nil},
		{"joined EOF and failure", errors.Join(io.EOF, readFailure), readFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := clientFor(t, DefaultConfig(), WithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(iotest.ErrReader(tc.bodyErr))}, nil
			})))
			req, err := c.NewRequest(t.Context(), http.MethodGet, "https://example.test/")
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := c.DoText(req); !errors.Is(err, tc.wantErr) {
				t.Fatalf("response error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestClosedPipeAttemptClassification(t *testing.T) {
	for _, tc := range []struct {
		name       string
		otherCause error
		kind       ErrorKind
	}{
		{"wrapped closed pipe", nil, KindTransport},
		{"closed pipe with timeout", context.DeadlineExceeded, KindTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transportErr := fmt.Errorf("transport failed: %w", errors.Join(io.ErrClosedPipe, tc.otherCause))
			var observed []Observation
			c := clientFor(t, DefaultConfig(), WithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, transportErr
			})), WithObserver(func(_ context.Context, event Observation) {
				if event.Phase == ObserveAttemptHeaders || event.Phase == ObserveCallDone {
					observed = append(observed, event)
				}
			}))
			req, err := c.NewRequest(t.Context(), http.MethodGet, "https://example.test/")
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Do(req)
			failure, ok := errors.AsType[*Error](err)
			if !ok || failure.Kind() != tc.kind {
				t.Fatalf("Do error = %v, want kind %q", err, tc.kind)
			}
			if !errors.Is(err, io.ErrClosedPipe) || tc.otherCause != nil && !errors.Is(err, tc.otherCause) {
				t.Fatalf("Do error lost a cause: %v", failure.Unwrap())
			}
			if attempts := failure.Attempts(); len(attempts) != 1 || attempts[0].Number != 1 || attempts[0].Kind != tc.kind {
				t.Errorf("attempt summaries = %+v, want one attempt with kind %q", attempts, tc.kind)
			}
			if len(observed) != 2 || observed[0].Phase != ObserveAttemptHeaders || observed[1].Phase != ObserveCallDone {
				t.Fatalf("unexpected observations: %+v", observed)
			}
			for _, event := range observed {
				if event.Kind != tc.kind {
					t.Errorf("%s observation kind = %q, want %q", event.Phase, event.Kind, tc.kind)
				}
			}
		})
	}
}

func TestClosingResponseBodyIsNotAnObservedFailure(t *testing.T) {
	var observed []Observation
	c := clientFor(t, DefaultConfig(), WithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("unread"))}, nil
	})), WithObserver(func(_ context.Context, event Observation) {
		if event.Phase == ObserveBodyDone || event.Phase == ObserveCallDone {
			observed = append(observed, event)
		}
	}))
	req, err := c.NewRequest(t.Context(), http.MethodGet, "https://example.test/")
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Stream(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := res.Body.Read(make([]byte, 1)); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("read after explicit close: %v", err)
	}
	if len(observed) != 2 || observed[0].Phase != ObserveBodyDone || observed[1].Phase != ObserveCallDone || observed[0].Kind != "" || observed[1].Kind != "" {
		t.Fatalf("unexpected observations: %+v", observed)
	}
}

func TestBodylessSuccessIgnoresContentEncoding(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "br")
		switch r.URL.Path {
		case "/no-content":
			w.WriteHeader(http.StatusNoContent)
		case "/reset":
			w.WriteHeader(http.StatusResetContent)
		default:
			w.Header().Set("Content-Length", "123456789")
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer s.Close()
	c := clientFor(t, tlsConfigFor(s))
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodHead, "/", http.StatusOK},
		{http.MethodGet, "/no-content", http.StatusNoContent},
		{http.MethodGet, "/reset", http.StatusResetContent},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			req, err := c.NewRequest(t.Context(), tc.method, tc.path)
			if err != nil {
				t.Fatal(err)
			}
			out := 42
			meta, err := c.DoDecode(req, &out, func(context.Context, ResponseMeta, io.Reader, any) error {
				return errors.New("decoder called for a bodyless response")
			})
			if err != nil || out != 42 || meta.StatusCode != tc.status {
				t.Fatalf("bodyless response: value=%d status=%d error=%v", out, meta.StatusCode, err)
			}
		})
	}
}

type blockingCloseBody struct {
	io.Reader
	started, release chan struct{}
}

func (b *blockingCloseBody) Close() error {
	close(b.started)
	<-b.release
	return nil
}

func TestShutdownWaitsForResponseBodyClose(t *testing.T) {
	for _, how := range []string{"caller", "cancellation", "helper"} {
		t.Run(how, func(t *testing.T) {
			body := &blockingCloseBody{strings.NewReader("sample"), make(chan struct{}), make(chan struct{})}
			c := clientFor(t, DefaultConfig(), WithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: body, ContentLength: 6}, nil
			})))
			release := sync.OnceFunc(func() { close(body.release) })
			defer release()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req, err := c.NewRequest(ctx, http.MethodGet, "https://example.test/")
			if err != nil {
				t.Fatal(err)
			}
			result := make(chan error, 1)
			if how == "helper" {
				go func() {
					_, _, err := c.DoText(req)
					result <- err
				}()
			} else {
				res, err := c.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				if how == "cancellation" {
					cancel()
				} else {
					go func() { result <- res.Body.Close() }()
				}
			}
			select {
			case <-body.started:
			case <-time.After(3 * time.Second):
				t.Fatal("native Close did not start")
			}
			stop, cancelStop := context.WithTimeout(t.Context(), 30*time.Millisecond)
			defer cancelStop()
			if err := c.Shutdown(stop); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Shutdown did not wait for the closing body: %v", err)
			}
			release()
			wait, cancelWait := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancelWait()
			if err := c.Shutdown(wait); err != nil {
				t.Fatalf("Shutdown after body closes: %v", err)
			}
			if how != "cancellation" {
				select {
				case err := <-result:
					if err != nil {
						t.Fatal(err)
					}
				case <-wait.Done():
					t.Fatal("caller did not finish after Close")
				}
			}
		})
	}
}

func TestPanickingAttemptClosesUnpublishedResponse(t *testing.T) {
	for _, phase := range []string{"header hook", "middleware after send"} {
		t.Run(phase, func(t *testing.T) {
			body := &countedReader{Reader: strings.NewReader("fixture")}
			rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
			})
			boom := errors.New("fixture panic")
			var opt Option
			if phase == "header hook" {
				opt = WithAfterHeaders(func(context.Context, AttemptResult) error { panic(boom) })
			} else {
				opt = WithAttemptMiddleware(func(next AttemptFunc) AttemptFunc {
					return func(r *http.Request, info AttemptInfo) (*http.Response, error) {
						_, err := next(r, info)
						if err != nil {
							return nil, err
						}
						panic(boom)
					}
				})
			}
			cfg := DefaultConfig()
			cfg.StreamTimeout = 0
			c := clientFor(t, cfg, WithRoundTripper(rt), opt)
			func() {
				defer func() {
					if got := recover(); got != boom { //nolint:errorlint // Assert the original panic value, including its identity.
						t.Fatalf("recovered %v, want original panic", got)
					}
				}()
				req, err := c.NewRequest(t.Context(), http.MethodGet, "https://example.test/stream")
				if err != nil {
					t.Fatal(err)
				}
				_, _ = c.Stream(req)
			}()
			if got := body.closed.Load(); got != 1 {
				t.Fatalf("unpublished body closed %d times, want once", got)
			}
		})
	}
}

func TestHelpersRejectUnhandledResponseCodings(t *testing.T) {
	for _, values := range [][]string{{"identity", "gzip"}, {"identity, gzip"}, {"", "br"}} {
		t.Run(fmt.Sprint(values), func(t *testing.T) {
			rt := roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("data: sample\n\n")),
					Header: http.Header{"Content-Encoding": values, "Content-Type": {"text/event-stream"}}}, nil
			})
			c := clientFor(t, DefaultConfig(), WithRoundTripper(rt))
			req := func() *http.Request {
				t.Helper()
				r, err := c.NewRequest(t.Context(), http.MethodGet, "https://example.test/data")
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			if data, _, err := c.DoBytes(req()); err == nil || len(data) != 0 {
				t.Fatalf("DoBytes delivered unsupported encoding: %q, %v", data, err)
			}
			var dst bytes.Buffer
			if _, err := c.Download(req(), &dst, DownloadOptions{}); err == nil || dst.Len() != 0 {
				t.Fatalf("Download delivered unsupported encoding: %q, %v", dst.String(), err)
			}
			if stream, err := c.OpenSSE(req(), DefaultSSEOptions()); err == nil {
				_ = stream.Close()
				t.Fatal("OpenSSE accepted unsupported encoding")
			}
		})
	}
}

func TestOwnedTransportInspectsAllCodingsBeforeGzipDecoding(t *testing.T) {
	for _, h2 := range []bool{false, true} {
		t.Run(fmt.Sprintf("http2=%t", h2), func(t *testing.T) {
			s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Accept-Encoding") != "gzip" {
					t.Error("default client did not advertise gzip")
				}
				w.Header().Set("Content-Encoding", "gzip")
				if r.URL.Path == "/mixed" {
					w.Header().Add("Content-Encoding", "br")
				}
				zip := gzip.NewWriter(w)
				_, _ = io.WriteString(zip, "fixture")
				_ = zip.Close()
			}))
			s.EnableHTTP2 = h2
			s.StartTLS()
			defer s.Close()
			c := clientFor(t, tlsConfigFor(s))
			req := func(path string) *http.Request {
				t.Helper()
				r, err := c.NewRequest(t.Context(), http.MethodGet, path)
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			if body, _, err := c.DoText(req("/ordinary")); err != nil || body != "fixture" {
				t.Fatalf("single gzip: %q, %v", body, err)
			}
			if body, _, err := c.DoText(req("/mixed")); err == nil || body != "" {
				t.Fatalf("mixed encoding was silently decoded: %q, %v", body, err)
			}
			res, err := c.Do(req("/mixed"))
			if err != nil {
				t.Fatal(err)
			}
			defer checkBodyClose(t, res.Body)
			body, err := io.ReadAll(res.Body)
			if res.Uncompressed || len(res.Header.Values("Content-Encoding")) != 2 || err != nil || bytes.Equal(body, []byte("fixture")) || (res.ProtoMajor == 2) != h2 {
				t.Fatalf("raw response lost coding metadata or bytes: %s, %v, %v", res.Proto, res.Header, err)
			}
		})
	}
}

func TestAutoGzipPreservesNativeOptOuts(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Test-Accept-Encoding", r.Header.Get("Accept-Encoding"))
		w.Header().Set("Content-Encoding", "gzip")
		if r.Method != http.MethodHead {
			zip := gzip.NewWriter(w)
			_, _ = io.WriteString(zip, "sample")
			_ = zip.Close()
		}
	}))
	defer s.Close()
	for _, tc := range []struct {
		name, method, header, value, accept string
		identity, template                  bool
	}{
		{name: "explicit accept", method: http.MethodGet, header: "Accept-Encoding", value: "gzip", accept: "gzip"},
		{name: "range", method: http.MethodGet, header: "Range", value: "bytes=0-99"},
		{name: "head", method: http.MethodHead},
		{name: "identity mode", method: http.MethodGet, identity: true},
		{name: "template compression disabled", method: http.MethodGet, template: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tlsConfigFor(s)
			var options []Option
			if tc.identity {
				cfg.Transport.Compression = CompressionIdentity
			}
			if tc.template {
				cfg.Transport = DefaultConfig().Transport
				template := s.Client().Transport.(*http.Transport).Clone()
				template.DisableCompression = true
				options = append(options, WithTransport(template))
			}
			c := clientFor(t, cfg, options...)
			req, err := c.NewRequest(t.Context(), tc.method, "/")
			if err != nil {
				t.Fatal(err)
			}
			if tc.header != "" {
				req.Header.Set(tc.header, tc.value)
			}
			res, err := c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer checkBodyClose(t, res.Body)
			if res.Uncompressed || res.Header.Get("Content-Encoding") != "gzip" || res.Header.Get("X-Test-Accept-Encoding") != tc.accept {
				t.Fatalf("unexpected gzip negotiation: %t, %v", res.Uncompressed, res.Header)
			}
		})
	}
}

func TestSSETransientReconnectFailureUsesRemainingBudget(t *testing.T) {
	for _, tc := range []struct {
		name       string
		budget     int
		firstFails bool
		badStatus  bool
		want       []string
		wantReset  bool
	}{
		{"retry reconnect", 2, false, false, []string{"", "7", "7"}, false},
		{"budget exhausted", 1, false, false, []string{"", "7"}, true},
		{"initial error", 2, true, false, []string{""}, true},
		{"non-transient status", 2, false, true, []string{"", "7"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cursors []string
			transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				cursors = append(cursors, r.Header.Get("Last-Event-ID"))
				switch len(cursors) {
				case 1:
					if !tc.firstFails {
						return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
							Body: &resetAfterBody{strings.NewReader("id: 7\ndata: sample\n\n")}}, nil
					}
				case 2:
					if tc.badStatus {
						return &http.Response{StatusCode: http.StatusUnauthorized, Body: http.NoBody}, nil
					}
				default:
					return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
				}
				return nil, syscall.ECONNRESET
			})
			c := clientFor(t, DefaultConfig(), WithRoundTripper(transport))
			cfg := DefaultSSEOptions()
			cfg.MaxReconnects = tc.budget
			cfg.ReconnectDelay, cfg.MaxReconnectDelay = time.Millisecond, time.Millisecond
			req, err := c.NewRequest(t.Context(), http.MethodGet, "https://example.test/events")
			if err != nil {
				t.Fatal(err)
			}
			err = c.ReceiveSSE(req, cfg, func(context.Context, Event) error { return nil })
			if !reflect.DeepEqual(cursors, tc.want) || errors.Is(err, syscall.ECONNRESET) != tc.wantReset || (err != nil) != (tc.wantReset || tc.badStatus) {
				t.Fatalf("cursors = %v, want %v; error = %v", cursors, tc.want, err)
			}
		})
	}
}
