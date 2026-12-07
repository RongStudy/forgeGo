// Package httpclient provides bounded, explicitly owned outbound HTTP clients.
// The package supports streaming requests and responses, file transfers, SSE,
// and opt-in transport and request-pipeline extensions.
package httpclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"time"
)

// ErrorKind describes the phase or cause of an HTTP client failure.
type ErrorKind string

const (
	KindRequest    ErrorKind = "request"
	KindEncode     ErrorKind = "encode"
	KindDecode     ErrorKind = "decode"
	KindDNS        ErrorKind = "dns"
	KindConnect    ErrorKind = "connect"
	KindTimeout    ErrorKind = "timeout"
	KindTLS        ErrorKind = "tls"
	KindCanceled   ErrorKind = "canceled"
	KindTransport  ErrorKind = "transport"
	KindHTTPStatus ErrorKind = "http_status"
	KindBodyRead   ErrorKind = "body_read"
	KindBodyWrite  ErrorKind = "body_write"
	KindLimit      ErrorKind = "limit"
	KindAuth       ErrorKind = "auth"
	KindPolicy     ErrorKind = "policy"
	KindHook       ErrorKind = "hook"
)

// Stable errors that can be inspected with errors.Is.
var (
	ErrRequestTooLarge    = errors.New("httpclient: request body exceeds limit")
	ErrResponseTooLarge   = errors.New("httpclient: response body exceeds limit")
	ErrClientClosed       = errors.New("httpclient: client is shutting down")
	ErrClientNotFound     = errors.New("httpclient: named client not found")
	ErrNativeAccessDenied = errors.New("httpclient: native access denied by target policy")
	ErrReservedHeader     = errors.New("httpclient: reserved request header")
)

// ResponseMeta describes a response without retaining its body. Use Headers
// only when raw headers are needed; they can contain secrets.
type ResponseMeta struct {
	StatusCode, Attempts, RetryCount int
	Protocol, Method, Origin, Route  string
	Duration                         time.Duration
	headers                          http.Header
	summaries                        []AttemptSummary
	exhausted                        bool
	transientBeforeHeaders           bool
}

// Headers returns a private copy of the raw response headers.
func (m ResponseMeta) Headers() http.Header { return m.headers.Clone() }

// String intentionally omits URLs, headers and caller-provided route values.
func (m ResponseMeta) String() string {
	return fmt.Sprintf("httpclient response (status=%d attempts=%d)", m.StatusCode, m.Attempts)
}

// GoString has the same redaction as String.
func (m ResponseMeta) GoString() string { return m.String() }

// AttemptSummary describes an attempt without secret values or raw causes.
type AttemptSummary struct {
	Number, StatusCode int
	Kind               ErrorKind
	Elapsed            time.Duration
}

// Error classifies a failure without exposing causes or previews in formatting.
type Error struct {
	kind      ErrorKind
	op        string
	meta      ResponseMeta
	cause     error
	preview   []byte
	truncated bool
}

func (e *Error) Error() string {
	if e.meta.StatusCode != 0 {
		return fmt.Sprintf("httpclient: %s: %s (status=%d)", e.op, e.kind, e.meta.StatusCode)
	}
	return fmt.Sprintf("httpclient: %s: %s", e.op, e.kind)
}

func (e *Error) GoString() string   { return e.Error() }
func (e *Error) Unwrap() error      { return e.cause }
func (e *Error) Kind() ErrorKind    { return e.kind }
func (e *Error) Op() string         { return e.op }
func (e *Error) Meta() ResponseMeta { return e.meta }

// Preview returns a copy of the bounded diagnostic bytes. Do not log them by default.
func (e *Error) Preview() (body []byte, truncated bool) { return slices.Clone(e.preview), e.truncated }

// Attempts returns the summaries available for this failure.
func (e *Error) Attempts() []AttemptSummary {
	if len(e.meta.summaries) != 0 {
		return slices.Clone(e.meta.summaries)
	}
	if e.meta.Attempts == 0 {
		return nil
	}
	return []AttemptSummary{{e.meta.Attempts, e.meta.StatusCode, e.kind, e.meta.Duration}}
}

func errorKind(err error) ErrorKind {
	if err == nil {
		return ""
	}
	return classify(err, KindTransport)
}

// hasOnlyCause matches a sentinel through wrappers with a single cause.
func hasOnlyCause(err, target error) bool {
	for err != nil {
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			causes := joined.Unwrap()
			if len(causes) != 1 {
				return false
			}
			err = causes[0]
			continue
		}
		cause := errors.Unwrap(err)
		if cause == nil {
			return errors.Is(err, target)
		}
		err = cause
	}
	return false
}

func failure(op string, kind ErrorKind, cause error) *Error {
	return &Error{op: op, kind: kind, cause: cause}
}

func classify(err error, fallback ErrorKind) ErrorKind {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return KindTimeout
	case errors.Is(err, context.Canceled):
		return KindCanceled
	case errors.Is(err, ErrRequestTooLarge), errors.Is(err, ErrResponseTooLarge):
		return KindLimit
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return KindDNS
	}
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return KindTLS
	}
	if _, ok := errors.AsType[tls.RecordHeaderError](err); ok {
		return KindTLS
	}
	if _, ok := errors.AsType[tls.AlertError](err); ok {
		return KindTLS
	}
	if _, ok := errors.AsType[x509.UnknownAuthorityError](err); ok {
		return KindTLS
	}
	if e, ok := errors.AsType[interface {
		error
		Timeout() bool
	}](err); ok && e.Timeout() {
		return KindTimeout
	}
	if e, ok := errors.AsType[*net.OpError](err); ok && e.Op == "dial" {
		return KindConnect
	}
	if e, ok := errors.AsType[*Error](err); ok {
		return e.kind
	}
	return fallback
}
