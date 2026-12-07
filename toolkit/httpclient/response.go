package httpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"
)

type boundedReader struct {
	r        io.Reader
	left     int64
	tooLarge error
	terminal error
}

func (r *boundedReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.terminal != nil {
		return 0, r.terminal
	}
	if r.left == 0 {
		var probe [1]byte
		n, err := r.r.Read(probe[:])
		if n != 0 {
			err = errors.Join(r.tooLarge, nonEOF(err))
		}
		r.terminal = err
		return 0, err
	}
	if int64(len(p)) > r.left {
		p = p[:r.left]
	}
	n, err := r.r.Read(p)
	r.left -= int64(n)
	r.terminal = err
	return n, err
}

type responseBody struct {
	boundedReader
	input       *onceBody
	ctx         context.Context
	cancel      context.CancelCauseFunc
	finish      func()
	stopCancel  func() bool
	meta        ResponseMeta
	idle        time.Duration
	finishOnEOF bool
	mu          sync.Mutex
	finished    bool
	readID      uint64
	result      error
	onDone      func(error, int64)
	readBytes   int64
}

func newResponseBody(in io.ReadCloser, ctx context.Context, cancel context.CancelCauseFunc, finish func(), limit int64, idle time.Duration, meta ResponseMeta, consume bool, onDone func(error, int64)) *responseBody {
	b := &responseBody{input: &onceBody{ReadCloser: in}, ctx: ctx, cancel: cancel, finish: finish, idle: idle, meta: meta,
		finishOnEOF:   !consume,
		onDone:        onDone,
		boundedReader: boundedReader{r: in, left: limit, tooLarge: ErrResponseTooLarge}}
	b.mu.Lock()
	b.stopCancel = context.AfterFunc(ctx, func() {
		_ = b.end(contextError(ctx), true)
	})
	b.mu.Unlock()
	return b
}

// end releases the managed operation after any native Close it owns returns.
// A raw caller can also finish by reading EOF, then close the body separately.
func (b *responseBody) end(err error, closeBody bool) error {
	b.mu.Lock()
	if b.finished {
		b.mu.Unlock()
		if closeBody {
			return b.closeInput()
		}
		return nil
	}
	b.finished, b.result = true, err
	if closeBody && err == nil {
		b.result = io.ErrClosedPipe
	}
	b.stopCancel()
	n := b.readBytes
	b.mu.Unlock()
	defer b.finish()
	var closeErr error
	if closeBody {
		if !isCleanEOF(err) {
			// Unblock concurrent reads that rely on the request context, while
			// keeping this operation active until the native Close returns.
			b.cancel(nil)
		}
		closeErr = b.closeInput()
	}
	if b.onDone != nil {
		if err == nil || isCleanEOF(err) {
			err = closeErr
		}
		b.onDone(err, n)
	}
	return closeErr
}

func (b *responseBody) Read(p []byte) (n int, err error) {
	b.mu.Lock()
	if b.finished {
		err := b.result
		b.mu.Unlock()
		return 0, b.readError(err)
	}
	b.readID++
	id := b.readID
	b.mu.Unlock()
	var timer *time.Timer
	if b.idle > 0 && len(p) != 0 {
		timer = time.AfterFunc(b.idle, func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			if !b.finished && b.readID == id {
				b.cancel(context.DeadlineExceeded)
			}
		})
	}
	n, err = b.boundedReader.Read(p)
	b.mu.Lock()
	b.readBytes += int64(n)
	b.readID++
	if timer != nil {
		timer.Stop()
	}
	if b.finished {
		err = b.result
	} else if e := contextError(b.ctx); e != nil {
		err = errors.Join(nonEOF(err), e)
	}
	b.mu.Unlock()
	if err != nil {
		if !isCleanEOF(err) {
			// Release on terminal errors even if the caller delays its final Close.
			_ = b.end(err, true)
		} else if b.finishOnEOF {
			_ = b.end(io.EOF, false)
		}
	}
	return n, b.readError(err)
}

func (b *responseBody) readError(err error) error {
	if err == nil {
		return nil
	}
	if isCleanEOF(err) {
		return io.EOF
	}
	return responseFailure("read response body", classify(err, KindBodyRead), b.meta, err)
}

func (b *responseBody) Close() error {
	return b.end(nil, true)
}

// closeInput releases the native body without ending the operation's budget.
func (b *responseBody) closeInput() error {
	if err := b.input.Close(); err != nil {
		return responseFailure("close response body", classify(err, KindBodyRead), b.meta, err)
	}
	return nil
}

func nonEOF(err error) error {
	if isCleanEOF(err) {
		return nil
	}
	return err
}

// isCleanEOF recognizes wrapped EOF without discarding other joined errors.
func isCleanEOF(err error) bool {
	return hasOnlyCause(err, io.EOF)
}

// Decoder consumes one checked success response without taking body ownership.
type Decoder func(context.Context, ResponseMeta, io.Reader, any) error

// DoJSON checks for a successful status and decodes one JSON value. An empty
// success leaves out unchanged; a nil out discards the bounded body.
func (c *Client) DoJSON(req *http.Request, out any, opts ...CallOption) (ResponseMeta, error) {
	return c.DoDecode(req, out, decodeJSON, opts...)
}

func decodeJSON(_ context.Context, meta ResponseMeta, reader io.Reader, out any) error {
	if raw := meta.headers.Get("Content-Type"); raw != "" {
		if !isJSONType(raw) {
			return errors.New("response is not JSON")
		}
	}
	d := json.NewDecoder(reader)
	if err := d.Decode(out); err != nil {
		return err
	}
	var extra json.RawMessage
	err := d.Decode(&extra)
	if err == io.EOF {
		return nil
	}
	if err == nil {
		return errors.New("unexpected JSON after first value")
	}
	return err
}

func isJSONType(raw string) bool {
	kind, _, err := mime.ParseMediaType(raw)
	return err == nil && (kind == "application/json" || strings.HasSuffix(kind, "+json"))
}

// GetJSON constructs and executes a GET request.
func (c *Client) GetJSON(ctx context.Context, target string, out any, opts ...RequestOption) (ResponseMeta, error) {
	req, err := c.NewRequest(ctx, http.MethodGet, target, opts...)
	if err != nil {
		return ResponseMeta{}, err
	}
	return c.DoJSON(req, out)
}

// PostJSON constructs and executes a POST request with a JSON body.
func (c *Client) PostJSON(ctx context.Context, target string, in, out any, opts ...RequestOption) (ResponseMeta, error) {
	options := make([]RequestOption, 0, len(opts)+1)
	options = append(options, WithBody(JSON(in)))
	options = append(options, opts...)
	req, err := c.NewRequest(ctx, http.MethodPost, target, options...)
	if err != nil {
		return ResponseMeta{}, err
	}
	return c.DoJSON(req, out)
}

// DoBytes returns bounded success bytes and metadata. An error returns no partial bytes.
func (c *Client) DoBytes(req *http.Request, opts ...CallOption) (data []byte, meta ResponseMeta, err error) {
	meta, err = c.consume(req, opts, func(_ context.Context, _ ResponseMeta, r io.Reader) error {
		var e error
		data, e = io.ReadAll(r)
		return e
	})
	if err == nil && req != nil && isJSONType(meta.headers.Get("Content-Type")) {
		c.logJSON(req.Context(), data)
	}
	if err != nil || len(data) == 0 {
		data = nil
	}
	return data, meta, err
}

// DoText reads success bytes as a string without implicit charset conversion.
func (c *Client) DoText(req *http.Request, opts ...CallOption) (string, ResponseMeta, error) {
	b, meta, err := c.DoBytes(req, opts...)
	return string(b), meta, err
}

// DoDecode runs a custom decoder only for a nonempty success body and verifies
// any unread remainder still fits the body limit.
func (c *Client) DoDecode(req *http.Request, out any, dec Decoder, opts ...CallOption) (ResponseMeta, error) {
	return c.consume(req, opts, func(ctx context.Context, meta ResponseMeta, r io.Reader) error {
		if out == nil {
			_, err := io.Copy(io.Discard, r)
			return err
		}
		// Detect a truly empty body without conflating it with whitespace JSON.
		var prefix [1]byte
		n, err := io.ReadFull(r, prefix[:])
		if n == 0 && isCleanEOF(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if dec == nil {
			return failure("decode response", KindDecode, errors.New("missing decoder"))
		}
		r = io.MultiReader(bytes.NewReader(prefix[:n]), r)
		var captured *logCapture
		if l := c.cfg.Logging; c.ext.log != nil && l.Enabled && l.LogBody && len(l.BodyJSONAllowPaths) != 0 && c.cfg.Target.Mode != TargetPublicOnly && isJSONType(meta.headers.Get("Content-Type")) {
			captured = &logCapture{limit: l.MaxBodyLogBytes}
			r = io.TeeReader(r, captured)
		}
		for _, h := range c.ext.decode {
			if err := h(ctx, meta); err != nil {
				return failure("before decode", KindHook, err)
			}
		}
		if err := dec(ctx, meta, r, out); err != nil {
			return failure("decode response", classify(err, KindDecode), err)
		}
		// Prefer Discard.ReadFrom's pooled scratch space over MultiReader.WriteTo.
		_, err = io.Copy(io.Discard, struct{ io.Reader }{r})
		if err == nil && captured != nil && !captured.overflow && ctx.Err() == nil {
			c.logJSON(ctx, captured.data)
		}
		return err
	})
}

type logCapture struct {
	limit    int64
	data     []byte
	overflow bool
}

func (w *logCapture) Write(p []byte) (int, error) {
	if !w.overflow {
		if int64(len(w.data))+int64(len(p)) > w.limit {
			w.data = nil
			w.overflow = true
		} else {
			w.data = append(w.data, p...)
		}
	}
	return len(p), nil
}

func (c *Client) consume(req *http.Request, opts []CallOption, read func(context.Context, ResponseMeta, io.Reader) error) (meta ResponseMeta, err error) {
	res, meta, limit, err := c.execute(req, false, true, opts)
	if err != nil {
		// The only nonnil response on error has already been closed.
		return meta, err
	}
	body := res.Body.(*responseBody)
	defer func() {
		if e := body.closeInput(); e != nil {
			err = responseFailure("close response body", classify(err, KindBodyRead), meta, errors.Join(err, e))
		}
		_ = body.end(err, false)
		if err != nil {
			err = c.mapError(req.Context(), err)
		}
	}()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		maxPreview := min(c.cfg.Limits.MaxErrorPreviewBytes, limit)
		preview, readErr := io.ReadAll(io.LimitReader(res.Body, maxPreview+1))
		e := responseFailure("check response status", KindHTTPStatus, meta, readErr)
		e.truncated = int64(len(preview)) > maxPreview || errors.Is(readErr, ErrResponseTooLarge)
		e.preview = preview[:min(int64(len(preview)), maxPreview)]
		if meta.exhausted {
			return meta, newRetryError(e, meta.summaries)
		}
		return meta, e
	}
	ctx := body.ctx
	if body.input.ReadCloser != http.NoBody {
		if !identityEncoding(res.Header) {
			return meta, responseFailure("check content encoding", KindPolicy, meta, errors.New("unsupported response content encoding"))
		}
		if e := read(ctx, meta, body); e != nil {
			return meta, responseFailure("consume response", classify(e, KindBodyRead), meta, e)
		}
	}
	if e := contextError(ctx); e != nil {
		return meta, responseFailure("consume response", classify(e, KindBodyRead), meta, e)
	}
	return meta, nil
}
