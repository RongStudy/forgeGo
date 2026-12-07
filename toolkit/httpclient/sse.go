package httpclient

import (
	"bufio"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/httpclient/internal/attempt"
)

// ErrSSEStopped signals the server ended subscriptions with HTTP 204.
var ErrSSEStopped = errors.New("httpclient: SSE subscription stopped")

// Event is one complete SSE message.
type Event struct{ Type, ID, Data string }

// SSEState carries the cursor and optional reconnect delay across connections.
type SSEState struct {
	LastEventID   string
	RetryAfter    time.Duration
	HasRetryAfter bool
}

// SSEParserLimits bounds individual lines and assembled events.
type SSEParserLimits struct{ MaxLineBytes, MaxEventBytes int }

// SSEParser consumes a bounded SSE reader and reports its persistent state.
type SSEParser interface {
	Next() (Event, error)
	State() SSEState
}

// SSEParserFactory creates a parser per connection without owning the reader.
type SSEParserFactory func(io.Reader, SSEState, SSEParserLimits) (SSEParser, error)

// SSEOptions configures stream-specific limits and opt-in reconnection.
type SSEOptions struct {
	ParserLimits                      SSEParserLimits
	HeartbeatTimeout                  time.Duration
	MaxReconnects                     int
	ReconnectDelay, MaxReconnectDelay time.Duration
	ParserFactory                     SSEParserFactory
}

// DefaultSSEOptions returns a bounded standard parser with reconnection disabled.
func DefaultSSEOptions() SSEOptions {
	return SSEOptions{ParserLimits: SSEParserLimits{64 << 10, 1 << 20}, ReconnectDelay: time.Second, MaxReconnectDelay: 30 * time.Second}
}

// SSEStream owns one connection. Only one goroutine may call Next.
type SSEStream struct {
	body      *responseBody
	ctx       context.Context
	parser    SSEParser
	meta      ResponseMeta
	limits    SSEParserLimits
	nextErr   error // only accessed by the goroutine calling Next
	closed    atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

// Meta returns the initial response metadata.
func (s *SSEStream) Meta() ResponseMeta { return s.meta }

// Close stops the stream and can run concurrently with Next.
func (s *SSEStream) Close() error {
	s.closed.Store(true)
	return s.close(nil)
}

func (s *SSEStream) close(err error) error {
	s.closeOnce.Do(func() {
		if s.closed.Load() && hasOnlyCause(err, io.ErrClosedPipe) {
			err = nil
		}
		s.closeErr = s.body.end(err, true)
	})
	return s.closeErr
}

func (s *SSEStream) interrupted() error {
	if err := contextError(s.ctx); err != nil {
		return err
	}
	if s.closed.Load() {
		return io.ErrClosedPipe
	}
	// Finishing the body cancels its private context with context.Canceled.
	// Preserve buffered events on read failures while honoring actual deadlines.
	if !errors.Is(context.Cause(s.body.ctx), context.Canceled) {
		return contextError(s.body.ctx)
	}
	return nil
}

// Next reads the next complete event. Once it returns an error, subsequent
// calls return the same error without reading the parser again.
func (s *SSEStream) Next() (Event, error) {
	if s.nextErr != nil {
		return Event{}, s.nextErr
	}
	var e Event
	err := s.interrupted()
	if err == nil {
		e, err = s.parser.Next()
		if interrupted := s.interrupted(); interrupted != nil {
			err = interrupted
		}
	}
	if err == nil && (len(e.Data)+len(e.ID)+len(e.Type) > s.limits.MaxEventBytes || !validEventID(e.ID)) {
		err = ErrResponseTooLarge
	}
	if err != nil {
		_ = s.close(err)
		if isCleanEOF(err) {
			err = io.EOF
		} else {
			err = responseFailure("read SSE event", classify(err, KindDecode), s.meta, err)
		}
		s.nextErr = err
		return Event{}, err
	}
	return e, nil
}

func validEventID(s string) bool { return strings.IndexFunc(s, control) < 0 }

func validateSSE(o SSEOptions) error {
	if o.ParserLimits.MaxLineBytes < 1 || o.ParserLimits.MaxEventBytes < o.ParserLimits.MaxLineBytes || o.ParserLimits.MaxEventBytes > 32<<20 || o.HeartbeatTimeout < 0 || o.MaxReconnects < 0 || o.MaxReconnects > 10 || o.ReconnectDelay <= 0 || o.MaxReconnectDelay < o.ReconnectDelay {
		return invalidConfig("SSE options")
	}
	return nil
}

func validSSERequest(req *http.Request) bool {
	return req != nil && (req.Method == http.MethodGet || req.Method == "") && !hasBody(req)
}

// OpenSSE checks status and media type before returning a caller-owned stream.
func (c *Client) OpenSSE(req *http.Request, cfg SSEOptions, opts ...CallOption) (*SSEStream, error) {
	return c.openSSE(req, cfg, nil, opts)
}

func (c *Client) openSSE(req *http.Request, cfg SSEOptions, previous *SSEState, opts []CallOption) (*SSEStream, error) {
	if !validSSERequest(req) {
		return nil, rejectBody(req, "SSE request must be GET without a body")
	}
	if err := validateSSE(cfg); err != nil {
		return nil, err
	}
	const cursorHeader = "Last-Event-Id"
	headers, err := normalizeHeaders(req.Header)
	if err != nil {
		return nil, failure("validate headers", KindPolicy, err)
	}
	var state SSEState
	if previous != nil {
		state = *previous
	} else if _, ok := headers[cursorHeader]; ok {
		state.LastEventID = headers.Get(cursorHeader)
	} else {
		state.LastEventID = c.cfg.DefaultHeaders.Get(cursorHeader)
	}
	if !validEventID(state.LastEventID) || len(state.LastEventID) > cfg.ParserLimits.MaxEventBytes {
		return nil, invalidConfig("SSE last event ID")
	}
	headers.Set("Accept", "text/event-stream")
	headers[cursorHeader] = nil // An empty cursor also clears a configured default.
	if state.LastEventID != "" {
		headers.Set(cursorHeader, state.LastEventID)
	}
	req = req.Clone(req.Context())
	req.Header = headers
	options := append(append([]CallOption(nil), opts...), CallOption{func(o *callOptions) error { o.idle = cfg.HeartbeatTimeout; o.responseMode = 2; return nil }})
	res, m, limit, err := c.execute(req, true, true, options)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusNoContent {
		return nil, responseFailure("open SSE", KindHTTPStatus, m, errors.Join(ErrSSEStopped, res.Body.Close()))
	}
	if res.StatusCode != http.StatusOK {
		return nil, c.rejectStatus(req.Context(), res, m, limit)
	}
	mt, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || mt != "text/event-stream" || !identityEncoding(res.Header) {
		maxPreview := min(limit, c.cfg.Limits.MaxErrorPreviewBytes)
		p, e := io.ReadAll(io.LimitReader(res.Body, maxPreview+1))
		x := responseFailure("check SSE media type", KindPolicy, m, errors.Join(err, e, res.Body.Close()))
		x.truncated = int64(len(p)) > maxPreview || errors.Is(e, ErrResponseTooLarge)
		x.preview = p[:min(int64(len(p)), maxPreview)]
		return nil, c.mapError(req.Context(), x)
	}
	factory := cfg.ParserFactory
	if factory == nil {
		factory = func(r io.Reader, s SSEState, l SSEParserLimits) (SSEParser, error) {
			return &eventParser{r: bufio.NewReader(r), state: s, limits: l, first: true}, nil
		}
	}
	body := res.Body.(*responseBody)
	transferred := false
	defer func() {
		if !transferred {
			_ = body.Close()
		}
	}()
	p, err := factory(struct{ io.Reader }{body}, state, cfg.ParserLimits)
	if err != nil || nilValue(p) {
		return nil, responseFailure("open SSE parser", KindDecode, m, errors.Join(err, body.Close()))
	}
	transferred = true
	return &SSEStream{body: body, ctx: req.Context(), parser: p, meta: m, limits: cfg.ParserLimits}, nil
}

// ReceiveSSE dispatches messages synchronously and optionally reconnects on a
// recoverable disconnect. A body close error ends delivery. The original
// context and stream total budget span all connections.
func (c *Client) ReceiveSSE(req *http.Request, cfg SSEOptions, onEvent func(context.Context, Event) error, opts ...CallOption) error {
	if !validSSERequest(req) || onEvent == nil {
		return rejectBody(req, "SSE request or handler")
	}
	if err := validateSSE(cfg); err != nil {
		return err
	}
	if !c.admit() {
		return ErrClientClosed
	}
	defer c.release()
	var call callOptions
	for _, option := range opts {
		if option.apply == nil {
			return invalidConfig("call option")
		}
		if err := option.apply(&call); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithCancelCause(req.Context())
	defer cancel(nil)
	stop := context.AfterFunc(c.life, func() { cancel(ErrClientClosed) })
	defer stop()
	timeout := c.cfg.StreamTimeout
	if call.timeout > 0 && (timeout == 0 || call.timeout < timeout) {
		timeout = call.timeout
	}
	if timeout > 0 {
		var drop context.CancelFunc
		ctx, drop = context.WithTimeoutCause(ctx, timeout, attempt.ErrDeadline)
		defer drop()
	}
	var state *SSEState
	for count := 0; ; count++ {
		s, err := c.openSSE(req.Clone(ctx), cfg, state, opts)
		if errors.Is(err, ErrSSEStopped) {
			return nil
		}
		var recoverable, cleanEOF bool
		if err != nil {
			// An initial open failure belongs to the ordinary HTTP retry policy.
			// Once a stream was open, transient reconnect failures consume the
			// same budget as interrupted response bodies, retaining the cursor.
			recoverable = state != nil && recoverableSSEOpen(err)
		} else {
			next, streamErr, terminal := receiveEvents(ctx, s, onEvent)
			if terminal {
				return streamErr
			}
			state, err = &next, streamErr
			recoverable, cleanEOF = recoverableSSE(err), isCleanEOF(err)
		}
		if e := contextError(ctx); e != nil {
			return errors.Join(err, e)
		}
		switch {
		case !recoverable:
			return err
		case count >= cfg.MaxReconnects:
			if cleanEOF {
				return nil
			}
			return err
		}
		d := cfg.ReconnectDelay
		if state.HasRetryAfter {
			d = min(cfg.MaxReconnectDelay, max(d, state.RetryAfter))
		}
		timer := time.NewTimer(d)
		select {
		case <-ctx.Done():
			timer.Stop()
			return contextError(ctx)
		case <-timer.C:
		}
	}
}

// A stream is owned here until delivery ends, including if caller code panics.
func receiveEvents(ctx context.Context, s *SSEStream, onEvent func(context.Context, Event) error) (state SSEState, err error, terminal bool) {
	defer func() {
		if closeErr := s.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
			terminal = true
		}
	}()
	for {
		event, err := s.Next()
		if err != nil {
			return s.parser.State(), err, false
		}
		if err := s.interrupted(); err != nil {
			return s.parser.State(), err, false
		}
		if err := onEvent(ctx, event); err != nil {
			return SSEState{}, err, true
		}
	}
}

func recoverableSSEOpen(err error) bool {
	// The request reached the transport but did not receive HTTP headers.
	// In particular, status, negotiation, parser, and auth failures are not
	// retried just because a wrapped cause looks transient.
	e, ok := errors.AsType[*Error](err)
	return ok && e.Meta().transientBeforeHeaders && transientNetworkError(err)
}

// recoverableSSE lists stream-consumption failures that justify a reconnect
// within the existing budget. Protocol, size and callback errors are not.
func recoverableSSE(err error) bool {
	return errors.Is(err, syscall.ECONNRESET) || isCleanEOF(err) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.DeadlineExceeded)
}

type eventParser struct {
	r             *bufio.Reader
	state         SSEState
	limits        SSEParserLimits
	first, skipLF bool
}

func (p *eventParser) State() SSEState { return p.state }
func (p *eventParser) line() (string, error) {
	b := make([]byte, 0, min(p.limits.MaxLineBytes, 256))
	for {
		v, err := p.r.ReadByte()
		if err != nil {
			return "", err
		}
		if p.skipLF {
			p.skipLF = false
			if v == '\n' {
				continue
			}
		}
		if v == '\r' || v == '\n' {
			p.skipLF = v == '\r'
			s := strings.ToValidUTF8(string(b), "\uFFFD")
			if p.first {
				p.first = false
				s = strings.TrimPrefix(s, "\uFEFF")
			}
			return s, nil
		}
		if len(b) >= p.limits.MaxLineBytes {
			return "", ErrResponseTooLarge
		}
		b = append(b, v)
	}
}

func (p *eventParser) Next() (Event, error) {
	var contents strings.Builder
	cursor := p.state.LastEventID
	event := ""
	size := 0
	for {
		line, err := p.line()
		if err != nil {
			return Event{}, err
		}
		if line == "" {
			// An incomplete block is discarded on disconnect, including its ID.
			p.state.LastEventID = cursor
			if contents.Len() != 0 {
				if event == "" {
					event = "message"
				}
				s := contents.String()
				return Event{event, p.state.LastEventID, s[:len(s)-1]}, nil
			}
			event = ""
			size = 0
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		size += len(line) + 1
		if size > p.limits.MaxEventBytes {
			return Event{}, ErrResponseTooLarge
		}
		key, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch key {
		case "data":
			contents.WriteString(value)
			contents.WriteByte('\n')
		case "id":
			if validEventID(value) {
				cursor = value
			}
		case "event":
			event = value
		case "retry":
			if v, e := strconv.ParseUint(value, 10, 64); e == nil && v <= uint64((1<<63-1)/int64(time.Millisecond)) {
				p.state.HasRetryAfter = true
				p.state.RetryAfter = time.Duration(v) * time.Millisecond
			}
		}
	}
}
