package httpclient

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func FuzzSSEParser(f *testing.F) {
	for _, seed := range []string{"\uFEFFdata: one\r\nid: 1\r\n\r\n", ": heartbeat\r\ndata:\n\n", "data: no terminator", "id:\x00\ndata: bad\n\n"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		p := eventParser{r: bufio.NewReader(strings.NewReader(s)), limits: SSEParserLimits{128, 256}, first: true}
		for i := 0; i <= len(s); i++ {
			event, err := p.Next()
			if err != nil {
				return
			}
			if len(event.Data) > 256 || !validEventID(event.ID) {
				t.Fatalf("invalid parser output: %#v", event)
			}
		}
		t.Fatal("parser did not make progress")
	})
}

func FuzzSuggestedFilename(f *testing.F) {
	for _, seed := range []string{`attachment; filename="a.txt"`, `attachment; filename="../a"`, `attachment; filename*=UTF-8''caf%C3%A9.txt`} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		name, err := SuggestedFilename(http.Header{"Content-Disposition": {s}})
		if err == nil && (name == "" || strings.ContainsAny(name, "/\\\x00") || name == "." || name == "..") {
			t.Fatalf("invalid filename %q", name)
		}
	})
}

func FuzzRequestPathParameter(f *testing.F) {
	for _, seed := range []string{"item 42", "百分号%", "?extra=value#fragment", "%2F", "..", "a/b", "a\\b", "a\x00b"} {
		f.Add(seed)
	}
	cfg := DefaultConfig()
	cfg.BaseURL = "https://fixture.test/api/"
	c, err := New(cfg)
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { _ = c.Shutdown(context.WithoutCancel(f.Context())) })
	f.Fuzz(func(t *testing.T, value string) {
		req, err := c.NewRequest(t.Context(), http.MethodGet, "items/{id}?fixed=1", WithPathParams(map[string]string{"id": value}))
		invalid := value == "" || value == "." || value == ".." || strings.ContainsAny(value, "/\\") || strings.IndexFunc(value, control) >= 0
		if invalid {
			if err == nil {
				t.Fatalf("accepted invalid path parameter %q", value)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if req.URL.Scheme != "https" || req.URL.Host != "fixture.test" || req.URL.Path != "/api/items/"+value ||
			req.URL.EscapedPath() != "/api/items/"+url.PathEscape(value) || req.URL.RawQuery != "fixed=1" || req.URL.Fragment != "" {
			t.Fatalf("unexpected URL %q for path parameter %q", req.URL, value)
		}
	})
}

func BenchmarkDoJSON(b *testing.B) {
	c, err := New(DefaultConfig(), WithRoundTripper(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"value":42}`))}, nil
	})))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = c.Shutdown(b.Context()) })
	b.ReportAllocs()
	for b.Loop() {
		var out struct {
			Value int `json:"value"`
		}
		if _, err := c.GetJSON(b.Context(), "https://fixture.test/items", &out); err != nil || out.Value != 42 {
			b.Fatalf("decode %d %v", out.Value, err)
		}
	}
}
