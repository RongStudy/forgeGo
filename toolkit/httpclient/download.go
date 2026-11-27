package httpclient

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ErrAtomicPublishUnsupported indicates that the filesystem cannot publish
// a completed file without risking replacement or partial visibility.
var ErrAtomicPublishUnsupported = errors.New("httpclient: atomic file publication unsupported")

// DownloadOptions configures progress and file publication.
type DownloadOptions struct {
	Progress          ProgressFunc
	Replace, SyncFile bool
}

// SuggestedFilename returns a safe basename, never an authorized output path.
func SuggestedFilename(h http.Header) (string, error) {
	_, params, err := mime.ParseMediaType(h.Get("Content-Disposition"))
	if err != nil {
		return "", failure("parse download filename", KindPolicy, err)
	}
	n := params["filename"]
	if n == "" || len(n) > 255 || n == "." || n == ".." || strings.TrimSpace(n) != n || strings.HasSuffix(n, ".") || strings.ContainsAny(n, "/\\:<>\"|?*") || strings.IndexFunc(n, control) >= 0 {
		return "", invalidConfig("download filename")
	}
	stem, _, _ := strings.Cut(strings.ToUpper(n), ".")
	stem = strings.TrimRight(stem, " ")
	if stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || stem == "CONIN$" || stem == "CONOUT$" {
		return "", invalidConfig("download filename")
	}
	if rest, ok := strings.CutPrefix(stem, "COM"); ok && strings.Contains("123456789¹²³", rest) && rest != "" && len([]rune(rest)) == 1 {
		return "", invalidConfig("download filename")
	}
	if rest, ok := strings.CutPrefix(stem, "LPT"); ok && strings.Contains("123456789¹²³", rest) && rest != "" && len([]rune(rest)) == 1 {
		return "", invalidConfig("download filename")
	}
	return n, nil
}

func (c *Client) downloadResponse(req *http.Request, opts []CallOption) (*http.Response, ResponseMeta, error) {
	if req != nil && req.Method == http.MethodHead {
		return nil, ResponseMeta{}, rejectBody(req, "download HEAD")
	}
	options := append(append([]CallOption(nil), opts...), CallOption{func(o *callOptions) error { o.responseMode = 1; return nil }})
	res, m, limit, err := c.execute(req, true, true, options)
	if err != nil {
		return nil, m, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, m, c.rejectStatus(req.Context(), res, m, limit)
	}
	if !identityEncoding(res.Header) {
		return nil, m, c.mapError(req.Context(), responseFailure("download encoding", KindPolicy, m, errors.Join(errors.New("unsupported content encoding"), res.Body.Close())))
	}
	return res, m, nil
}

func rejectBody(req *http.Request, op string) error {
	err := invalidConfig(op)
	if req != nil && hasBody(req) && !nilValue(req.Body) {
		err = errors.Join(err, req.Body.Close())
	}
	return failure(op, KindRequest, err)
}

func (c *Client) rejectStatus(ctx context.Context, res *http.Response, m ResponseMeta, limit int64) error {
	maxPreview := min(c.cfg.Limits.MaxErrorPreviewBytes, limit)
	p, err := io.ReadAll(io.LimitReader(res.Body, maxPreview+1))
	if b, ok := res.Body.(*responseBody); ok {
		b.end(responseFailure("check response status", KindHTTPStatus, m, err))
	}
	e := responseFailure("check response status", KindHTTPStatus, m, errors.Join(err, res.Body.Close()))
	e.truncated = int64(len(p)) > maxPreview || errors.Is(err, ErrResponseTooLarge)
	e.preview = p[:min(int64(len(p)), maxPreview)]
	if m.exhausted {
		return c.mapError(ctx, newRetryError(e, m.summaries))
	}
	return c.mapError(ctx, e)
}

// Download checks for 200 before copying into dst. It never closes dst or
// retries content after delivery begins; partial writes cannot be rolled back.
func (c *Client) Download(req *http.Request, dst io.Writer, cfg DownloadOptions, opts ...CallOption) (m ResponseMeta, err error) {
	if nilValue(dst) || cfg.Replace || cfg.SyncFile {
		return m, rejectBody(req, "download writer options")
	}
	res, m, err := c.downloadResponse(req, opts)
	if err != nil {
		return m, err
	}
	defer func() {
		body, managed := res.Body.(*responseBody)
		var closeErr error
		if managed {
			closeErr = body.closeInput()
		} else {
			closeErr = res.Body.Close()
		}
		err = errors.Join(err, closeErr)
		if err != nil {
			err = c.mapError(req.Context(), responseFailure("download", classify(err, KindBodyWrite), m, err))
		}
		if managed {
			// Finish with the outcome returned to the caller so the observed
			// call result matches it; end is a no-op if already finished.
			body.end(err)
		}
	}()
	return m, copyDownload(req, res, m, dst, cfg.Progress)
}

func copyDownload(req *http.Request, res *http.Response, m ResponseMeta, dst io.Writer, progress ProgressFunc) error {
	ctx := req.Context()
	if b, ok := res.Body.(*responseBody); ok {
		ctx = b.ctx
	}
	w := &progressWriter{dst: dst, ctx: ctx, fn: progress, progress: Progress{Attempt: m.Attempts, Total: res.ContentLength}}
	if _, err := io.Copy(w, res.Body); err != nil {
		return err
	}
	if err := contextError(ctx); err != nil {
		return err
	}
	return w.final()
}

// DownloadFile streams into a same-directory private temporary file, then
// atomically publishes it. The default never replaces an existing path.
func (c *Client) DownloadFile(req *http.Request, path string, cfg DownloadOptions, opts ...CallOption) (m ResponseMeta, err error) {
	if path == "" {
		return m, rejectBody(req, "download filename")
	}
	res, m, err := c.downloadResponse(req, opts)
	if err != nil {
		return m, err
	}
	body := res.Body.(*responseBody)
	responseClosed := false
	defer func() {
		if !responseClosed {
			err = errors.Join(err, body.closeInput())
		}
		if err != nil {
			err = c.mapError(req.Context(), responseFailure("download file", classify(err, KindBodyWrite), m, err))
		}
		body.end(err)
	}()
	f, err := os.CreateTemp(filepath.Dir(path), ".forge-download-*")
	if err != nil {
		return m, err
	}
	name := f.Name()
	closed := false
	defer func() {
		if !closed {
			err = errors.Join(err, f.Close())
		}
		if e := os.Remove(name); e != nil && !errors.Is(e, os.ErrNotExist) {
			err = errors.Join(err, e)
		}
	}()
	if err = copyDownload(req, res, m, f, cfg.Progress); err != nil {
		return m, err
	}
	if cfg.SyncFile {
		if err = f.Sync(); err != nil {
			return m, err
		}
	}
	err = f.Close()
	closed = true
	if err != nil {
		return m, err
	}
	// Close can report a read-side failure. Finish it before committing the file
	// and keep the operation's deadline active through the publication check.
	err = body.closeInput()
	responseClosed = true
	if err = errors.Join(err, contextError(body.ctx)); err != nil {
		return m, err
	}
	if cfg.Replace {
		return m, replaceDownload(name, path)
	}
	err = os.Link(name, path)
	if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.ENOSYS) || errors.Is(err, syscall.EXDEV) {
		err = errors.Join(ErrAtomicPublishUnsupported, err)
	}
	return m, err
}
