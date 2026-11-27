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
	"syscall"
	"testing"
	"time"
)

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
					if got := recover(); got != boom {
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
			defer res.Body.Close()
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
			defer res.Body.Close()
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
