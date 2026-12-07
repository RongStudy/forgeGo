package httpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"slices"
	"sync"
)

// Body describes a request payload, not a connection or a response.
type Body struct {
	contentType string
	reader      io.Reader
	open        BodyFactory
	encode      func() ([]byte, error)
	size        int64
	invalid     error
	oneShot     bool
	multipart   *MultipartSpec
	cleanup     func() error
}

// BodyFactory creates an independent reader with the same contents each time.
type BodyFactory func(context.Context) (io.ReadCloser, error)

// JSON encodes v as JSON during request construction.
func JSON(v any) Body {
	return Body{contentType: "application/json", encode: func() ([]byte, error) { return json.Marshal(v) }}
}

// Form creates a URL-encoded body, preserving repeated fields.
func Form(values url.Values) Body {
	return Bytes([]byte(values.Encode()), "application/x-www-form-urlencoded")
}

// Text creates a UTF-8 plain text body.
func Text(s string) Body { return Bytes([]byte(s), "text/plain; charset=utf-8") }

// Bytes snapshots p and uses contentType, which may be empty.
func Bytes(p []byte, contentType string) Body {
	p = slices.Clone(p)
	return Body{contentType: contentType, encode: func() ([]byte, error) { return p, nil }}
}

// Reader uses r once, without buffering it. A supplied io.Closer is transferred
// to the successfully constructed request.
func Reader(r io.Reader, contentType string) Body {
	return Body{reader: r, contentType: contentType, size: -1}
}

// Replayable uses a fresh body source when sent. A size of -1 means unknown.
func Replayable(open BodyFactory, contentType string, size int64) Body {
	return Body{open: open, contentType: contentType, size: size}
}

type lazyBody struct {
	mu        sync.Mutex
	opener    BodyFactory
	ctx       context.Context
	reader    io.ReadCloser
	closed    bool
	multipart bool
	cleanup   func() error
}

func (b *lazyBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	r := b.reader
	b.mu.Unlock()
	if r == nil {
		var err error
		r, err = b.opener(b.ctx)
		if err != nil {
			if !nilValue(r) {
				err = errors.Join(err, r.Close())
			}
			return 0, err
		}
		if nilValue(r) {
			return 0, errors.New("body factory returned no reader")
		}
		b.mu.Lock()
		if b.closed {
			b.mu.Unlock()
			return 0, errors.Join(io.ErrClosedPipe, r.Close())
		}
		b.reader = r
		b.mu.Unlock()
	}
	return r.Read(p)
}

func (b *lazyBody) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	r := b.reader
	b.mu.Unlock()
	var err error
	if r != nil {
		err = r.Close()
	}
	if b.cleanup != nil {
		err = errors.Join(err, b.cleanup())
	}
	return err
}

type onceBody struct {
	io.ReadCloser
	once sync.Once
	err  error
}

func (b *onceBody) Close() error {
	b.once.Do(func() { b.err = b.ReadCloser.Close() })
	return b.err
}

func (b Body) prepare(ctx context.Context, maxBytes int64) (io.Reader, error) {
	if b.invalid != nil {
		return nil, b.invalid
	}
	switch {
	case b.encode != nil:
		p, err := b.encode()
		if err != nil {
			return nil, failure("encode request", KindEncode, err)
		}
		if int64(len(p)) > maxBytes {
			return nil, failure("encode request", KindLimit, ErrRequestTooLarge)
		}
		return bytes.NewReader(p), nil
	case b.open != nil:
		if b.size < -1 {
			return nil, invalidConfig("body size")
		}
		if b.size > maxBytes {
			return nil, failure("construct request", KindLimit, ErrRequestTooLarge)
		}
		return &lazyBody{opener: b.open, ctx: ctx, multipart: b.multipart != nil, cleanup: b.cleanup}, nil
	case !nilValue(b.reader):
		return b.reader, nil
	default:
		return nil, invalidConfig("body source")
	}
}
