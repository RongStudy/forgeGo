package httpclient

import (
	"compress/gzip"
	"io"
	"iter"
	"net/http"
	"strings"
)

func contentCodings(h http.Header) iter.Seq[string] {
	return func(yield func(string) bool) {
		for key, values := range h {
			if !strings.EqualFold(key, "Content-Encoding") {
				continue
			}
			for _, field := range values {
				for token := range strings.SplitSeq(field, ",") {
					if token = strings.TrimSpace(token); token != "" && !yield(token) {
						return
					}
				}
			}
		}
	}
}

func identityEncoding(h http.Header) bool {
	for coding := range contentCodings(h) {
		if !strings.EqualFold(coding, "identity") {
			return false
		}
	}
	return true
}

func withCompression(t *http.Transport, enabled bool) http.RoundTripper {
	// Native auto-gzip checks only Header.Get, then deletes the entire header.
	// Inspect the full response before decoding so additional codings remain
	// visible to the helpers and to callers of Do/Stream.
	t.DisableCompression = true
	if enabled {
		return gzipTransport{t}
	}
	return t
}

type gzipTransport struct{ transport *http.Transport }

func (t gzipTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("Accept-Encoding") != "" || req.Header.Get("Range") != "" || req.Method == http.MethodHead {
		return t.transport.RoundTrip(req)
	}
	sent := req.Clone(req.Context())
	if sent.Header == nil {
		sent.Header = make(http.Header)
	}
	sent.Header.Set("Accept-Encoding", "gzip")
	res, err := t.transport.RoundTrip(sent)
	if err != nil || res == nil {
		return res, err
	}
	if res.Request == sent {
		res.Request = req
	}
	var gzipOnly bool
	for coding := range contentCodings(res.Header) {
		if gzipOnly || !strings.EqualFold(coding, "gzip") {
			return res, nil
		}
		gzipOnly = true
	}
	if gzipOnly && res.Body != nil && res.Body != http.NoBody {
		res.Body = &gzipResponseBody{ReadCloser: res.Body}
		res.Header.Del("Content-Encoding")
		res.Header.Del("Content-Length")
		res.ContentLength = -1
		res.Uncompressed = true
	}
	return res, nil
}

// Initialize on the first read, not on header receipt. Close uses the native
// body so cancellation can interrupt a blocked read without waiting on gzip.
type gzipResponseBody struct {
	io.ReadCloser
	reader *gzip.Reader
	err    error
}

func (b *gzipResponseBody) Read(p []byte) (int, error) {
	if b.reader == nil && b.err == nil {
		b.reader, b.err = gzip.NewReader(b.ReadCloser)
	}
	if b.err != nil {
		return 0, b.err
	}
	return b.reader.Read(p)
}
