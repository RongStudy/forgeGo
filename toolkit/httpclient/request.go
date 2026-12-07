package httpclient

import (
	"context"
	"errors"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// RequestOption configures request construction only. Its zero value is invalid.
type RequestOption struct{ apply func(*requestOptions) error }

type requestOptions struct {
	path    map[string]string
	query   url.Values
	headers http.Header
	body    *Body
}

// WithPathParams substitutes placeholders occupying whole path segments.
func WithPathParams(params map[string]string) RequestOption {
	params = maps.Clone(params)
	return RequestOption{func(o *requestOptions) error {
		if o.path == nil {
			o.path = make(map[string]string, len(params))
		}
		maps.Copy(o.path, params)
		return nil
	}}
}

// WithQuery replaces matching keys; repeated values are preserved.
func WithQuery(values url.Values) RequestOption {
	v := cloneQuery(values)
	return RequestOption{func(o *requestOptions) error {
		if o.query == nil {
			o.query = make(url.Values, len(v))
		}
		maps.Copy(o.query, v)
		return nil
	}}
}

func cloneQuery(values url.Values) url.Values {
	out := make(url.Values, len(values))
	for k, v := range values {
		out[k] = slices.Clone(v)
	}
	return out
}

// WithHeaders replaces matching headers after canonicalizing their names.
func WithHeaders(headers http.Header) RequestOption {
	h, err := normalizeHeaders(headers)
	return RequestOption{func(o *requestOptions) error {
		if err != nil {
			return failure("construct request", KindPolicy, err)
		}
		if o.headers == nil {
			o.headers = make(http.Header, len(h))
		}
		maps.Copy(o.headers, h)
		return nil
	}}
}

// WithBody supplies the request's one body.
func WithBody(body Body) RequestOption {
	return RequestOption{func(o *requestOptions) error {
		if o.body != nil {
			return invalidConfig("multiple request bodies")
		}
		o.body = &body
		return nil
	}}
}

func expandPath(target string, params map[string]string) (string, error) {
	path, query, hasQuery := strings.Cut(target, "?")
	if path == "" || strings.Contains(target, "#") || strings.HasPrefix(path, "//") || strings.Contains(path, "\\") {
		return "", errTarget
	}
	prefix := ""
	if scheme, rest, absolute := strings.Cut(path, "://"); absolute {
		host, tail, _ := strings.Cut(rest, "/")
		prefix, path = scheme+"://"+host, ""
		if strings.Contains(rest, "/") {
			path = "/" + tail
		}
	}
	parts := strings.Split(path, "/")
	used := make(map[string]bool, len(params))
	for i, part := range parts {
		if !strings.ContainsAny(part, "{}") {
			continue
		}
		if !strings.HasPrefix(part, "{") || !strings.HasSuffix(part, "}") || len(part) < 3 {
			return "", errors.New("invalid path placeholder")
		}
		name := part[1 : len(part)-1]
		v, ok := params[name]
		if !ok || strings.ContainsAny(name, "{}") || v == "" || v == "." || v == ".." || strings.ContainsAny(v, "/\\") || strings.IndexFunc(v, control) >= 0 {
			return "", errors.New("invalid path parameter")
		}
		parts[i] = url.PathEscape(v)
		used[name] = true
	}
	if len(used) != len(params) {
		return "", errors.New("unused path parameter")
	}
	path = prefix + strings.Join(parts, "/")
	if hasQuery {
		path += "?" + query
	}
	return path, nil
}

// NewRequest constructs a native request without opening a connection or a body factory.
func (c *Client) NewRequest(ctx context.Context, method, target string, opts ...RequestOption) (*http.Request, error) {
	if ctx == nil || !token(method) || strings.EqualFold(method, http.MethodConnect) {
		return nil, invalidConfig("request context or method")
	}
	if err := ctx.Err(); err != nil {
		return nil, failure("construct request", classify(err, KindRequest), err)
	}
	if c.stopped() {
		return nil, ErrClientClosed
	}
	var ro requestOptions
	for _, opt := range opts {
		if opt.apply == nil {
			return nil, invalidConfig("request option")
		}
		if err := opt.apply(&ro); err != nil {
			return nil, err
		}
	}
	target, err := expandPath(target, ro.path)
	if err != nil {
		return nil, failure("construct target", KindRequest, err)
	}
	u, err := url.Parse(target)
	if err != nil {
		return nil, failure("construct target", KindRequest, err)
	}
	if c.base != nil && u.Host == "" && u.Scheme == "" {
		u = c.base.ResolveReference(u)
	}
	if err := c.checkURL(u, false); err != nil {
		return nil, err
	}
	if len(ro.query) != 0 {
		query, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return nil, failure("construct query", KindRequest, err)
		}
		maps.Copy(query, ro.query)
		u.RawQuery = query.Encode()
	}
	var reader io.Reader
	if ro.body != nil {
		if ro.body.multipart != nil {
			prepared, err := prepareMultipart(*ro.body.multipart, c.cfg.Limits)
			if err != nil {
				return nil, err
			}
			ro.body = &prepared
		}
		contentType := ro.body.contentType
		if contentType != "" && ro.body.multipart != nil && len(ro.headers.Values("Content-Type")) != 0 && ro.headers.Get("Content-Type") != contentType {
			return nil, invalidConfig("multipart boundary")
		}
		if contentType != "" && len(ro.headers.Values("Content-Type")) == 0 {
			if _, _, err := mime.ParseMediaType(contentType); err != nil || strings.IndexFunc(contentType, control) >= 0 {
				return nil, invalidConfig("body content type")
			}
			if ro.headers == nil {
				ro.headers = make(http.Header)
			}
			ro.headers.Set("Content-Type", contentType)
		}
		reader, err = ro.body.prepare(ctx, c.cfg.Limits.MaxRequestBodyBytes)
		if err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), reader)
	if err != nil {
		return nil, failure("construct request", KindRequest, err)
	}
	for k, values := range ro.headers {
		req.Header[k] = slices.Clone(values)
	}
	if ro.body != nil && ro.body.reader != nil {
		// Reader is the explicitly one-shot API even when the dynamic reader
		// is among the types for which net/http automatically sets GetBody.
		req.GetBody = nil
	}
	if ro.body != nil && ro.body.open != nil {
		// Keep a native factory on the original for managed operation replay
		// and external composition. The sent attempt will not expose GetBody.
		req.ContentLength = ro.body.size
		if !ro.body.oneShot {
			opener, multipart := ro.body.open, ro.body.multipart != nil
			req.GetBody = func() (io.ReadCloser, error) {
				return &lazyBody{opener: opener, ctx: ctx, multipart: multipart}, nil
			}
		}
	}
	return req, nil
}
