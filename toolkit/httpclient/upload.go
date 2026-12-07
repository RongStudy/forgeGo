package httpclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// Progress measures local transfer bytes for one attempt; Total=-1 is unknown.
type Progress struct {
	Attempt            int
	Part               string
	Transferred, Total int64
}

// ProgressFunc observes transfer progress; a returned error cancels delivery.
type ProgressFunc func(context.Context, Progress) error

// FilePart supplies one open-per-attempt file or an explicitly one-shot Reader.
// Size=-1 means unknown. Successfully constructed requests own any supplied closer.
// Open runs on the upload goroutine and must return without panicking and honor
// context cancellation. Closing an io.ReadCloser should unblock
// its reads; a Reader without Close must return from Read on its own.
type FilePart struct {
	Field, Filename, ContentType string
	Open                         BodyFactory
	Reader                       io.Reader
	Size                         int64
}

// MultipartSpec describes repeated form values and streamed file parts.
type MultipartSpec struct {
	Fields url.Values
	Files  []FilePart
	// Progress runs on the upload goroutine. Return an error to stop delivery.
	Progress ProgressFunc
}

type uploadContextKey struct{}

// Multipart builds a streaming payload. Files are opened only on execution.
func Multipart(spec MultipartSpec) Body {
	spec.Fields = cloneQuery(spec.Fields)
	spec.Files = slices.Clone(spec.Files)
	return Body{multipart: &spec}
}

func prepareMultipart(spec MultipartSpec, limits Limits) (Body, error) {
	var count int
	var metadata int64
	valid := func(s string) bool { return s != "" && strings.IndexFunc(s, control) < 0 }
	keys := make([]string, 0, len(spec.Fields))
	for k, values := range spec.Fields {
		if !valid(k) {
			return Body{}, invalidConfig("multipart field")
		}
		keys = append(keys, k)
		for _, v := range values {
			count++
			metadata += int64(len(k) + len(v))
		}
	}
	slices.Sort(keys)
	oneShot := false
	for _, f := range spec.Files {
		count++
		metadata += int64(len(f.Field) + len(f.Filename) + len(f.ContentType))
		if !valid(f.Field) || !valid(f.Filename) || strings.ContainsAny(f.Filename, "/\\") || f.Filename == "." || f.Filename == ".." || f.Size < -1 || (f.Open == nil) == nilValue(f.Reader) {
			return Body{}, invalidConfig("multipart file")
		}
		if f.ContentType != "" {
			if _, _, err := mime.ParseMediaType(f.ContentType); err != nil || !valid(f.ContentType) {
				return Body{}, invalidConfig("multipart media type")
			}
		}
		oneShot = oneShot || f.Open == nil
	}
	if count == 0 || count > limits.MaxMultipartParts || metadata > limits.MaxMultipartMetadataBytes {
		return Body{}, invalidConfig("multipart part limits")
	}
	spec.Files = slices.Clone(spec.Files)
	var supplied []*onceBody
	for i := range spec.Files {
		if r, ok := spec.Files[i].Reader.(io.ReadCloser); ok {
			b := &onceBody{ReadCloser: r}
			supplied = append(supplied, b)
			spec.Files[i].Reader = b
		}
	}
	cleanup := func() error {
		var err error
		for _, b := range supplied {
			err = errors.Join(err, b.Close())
		}
		return err
	}
	b := multipart.NewWriter(io.Discard).Boundary()
	writeParts := func(ctx context.Context, w io.Writer, file func(io.Writer, FilePart) error) error {
		mw := multipart.NewWriter(w)
		if err := mw.SetBoundary(b); err != nil {
			return err
		}
		for _, k := range keys {
			for _, v := range spec.Fields[k] {
				if err := mw.WriteField(k, v); err != nil {
					return err
				}
			}
		}
		for _, f := range spec.Files {
			if err := ctx.Err(); err != nil {
				return err
			}
			h := make(textproto.MIMEHeader)
			h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": f.Field, "filename": f.Filename}))
			typ := f.ContentType
			if typ == "" {
				typ = "application/octet-stream"
			}
			h.Set("Content-Type", typ)
			p, err := mw.CreatePart(h)
			if err != nil {
				return err
			}
			if err := file(p, f); err != nil {
				return err
			}
		}
		return mw.Close()
	}
	var wire countWriter
	if err := writeParts(context.Background(), &wire, func(io.Writer, FilePart) error { return nil }); err != nil {
		return Body{}, err
	}
	if int64(wire) > limits.MaxMultipartMetadataBytes {
		return Body{}, invalidConfig("multipart encoded metadata limit")
	}
	size := int64(wire)
	for _, f := range spec.Files {
		if f.Size < 0 {
			size = -1
			break
		}
		if f.Size > limits.MaxRequestBodyBytes-size {
			return Body{}, failure("construct multipart", KindLimit, ErrRequestTooLarge)
		}
		size += f.Size
	}
	open := func(ctx context.Context) (io.ReadCloser, error) {
		uploadCtx, _ := ctx.Value(uploadContextKey{}).(context.Context)
		responseCtx := ctx
		if uploadCtx != nil {
			ctx = uploadCtx
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithCancel(ctx)
		pr, pw := io.Pipe()
		m := &uploadPipe{PipeReader: pr, cancel: cancel}
		// The operation can end independently of the upload source. Unblock
		// pipe I/O on its cancellation, even if closing the source takes time.
		m.stopResponse = context.AfterFunc(responseCtx, func() { _ = pr.Close() })
		m.mu.Lock()
		m.stop = context.AfterFunc(ctx, func() { _ = m.closeSource() })
		m.mu.Unlock()
		go func() {
			err := writeParts(ctx, pw, func(dst io.Writer, f FilePart) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				var r io.Reader = f.Reader
				if f.Open != nil {
					src, e := f.Open(ctx)
					if e != nil {
						if !nilValue(src) {
							e = errors.Join(e, src.Close())
						}
						return e
					}
					if nilValue(src) {
						return errors.New("missing multipart source")
					}
					r = src
				}
				var once *onceBody
				if rc, ok := r.(io.ReadCloser); ok {
					once = &onceBody{ReadCloser: rc}
					if !m.set(once) {
						_ = once.Close()
						return io.ErrClosedPipe
					}
				}
				info, _ := ctx.Value(attemptKey{}).(*attemptState)
				number := 1
				if info != nil {
					number = info.number
				}
				dst = &progressWriter{dst: dst, ctx: ctx, fn: spec.Progress, progress: Progress{Attempt: number, Part: f.Field, Total: f.Size}}
				n, e := io.Copy(dst, r)
				if e == nil && f.Size >= 0 && n != f.Size {
					e = io.ErrUnexpectedEOF
				}
				if e == nil {
					e = dst.(*progressWriter).final()
				}
				if once != nil {
					e = errors.Join(e, once.Close())
					m.set(nil)
				}
				return e
			})
			if err != nil {
				// The pipe treats a bare EOF as success. An error from a file
				// factory, progress callback or cleanup must fail the upload.
				err = fmt.Errorf("write multipart body: %w", err)
			}
			_ = pw.CloseWithError(err)
		}()
		return m, nil
	}
	return Body{multipart: &spec, open: open, size: size, contentType: "multipart/form-data; boundary=" + b, oneShot: oneShot, cleanup: cleanup}, nil
}

type countWriter int64

func (n *countWriter) Write(p []byte) (int, error) { *n += countWriter(len(p)); return len(p), nil }

type uploadPipe struct {
	*io.PipeReader
	mu           sync.Mutex
	active       io.Closer
	closed       bool
	stop         func() bool
	stopResponse func() bool
	cancel       context.CancelFunc
}

func (p *uploadPipe) set(in io.Closer) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	p.active = in
	return true
}
func (p *uploadPipe) Close() error {
	p.stopResponse()
	return errors.Join(p.PipeReader.Close(), p.closeSource())
}

func (p *uploadPipe) closeSource() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	active := p.active
	stop := p.stop
	p.mu.Unlock()
	if stop != nil {
		stop()
	}
	p.cancel()
	// Leave the pipe to the producer and the transport. Canceling a source
	// after final headers must not turn the EOF of a completed upload into
	// a pipe error or prematurely interrupt the response.
	if active != nil {
		return active.Close()
	}
	return nil
}

type progressWriter struct {
	dst      io.Writer
	ctx      context.Context
	fn       ProgressFunc
	progress Progress
	last     time.Time
	notified int64
}

func (w *progressWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	n, e := w.dst.Write(p)
	w.progress.Transferred += int64(n)
	if e == nil && n < len(p) {
		e = io.ErrShortWrite
	}
	if e == nil && w.fn != nil && time.Since(w.last) >= 200*time.Millisecond {
		e = w.notify()
	}
	return n, e
}
func (w *progressWriter) notify() error {
	w.last = time.Now()
	w.notified = w.progress.Transferred
	return w.fn(w.ctx, w.progress)
}
func (w *progressWriter) final() error {
	if w.fn != nil && (w.last.IsZero() || w.notified != w.progress.Transferred) {
		return w.notify()
	}
	return nil
}
