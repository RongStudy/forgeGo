package config

import (
	"errors"
	"fmt"
)

var (
	// ErrEnvironment means no supported environment was explicitly selected.
	ErrEnvironment = errors.New("unsupported or unspecified configuration environment")
	// ErrSchema means schemas, bindings, or programmatic inputs are invalid.
	ErrSchema = errors.New("invalid configuration schema or options")
	// ErrSource means a configuration source could not be read or parsed.
	ErrSource = errors.New("configuration source could not be loaded")
	// ErrDecode means a value does not match its registered schema.
	ErrDecode = errors.New("configuration value does not match schema")
	// ErrUnknownField means a field or section is not declared by a schema.
	ErrUnknownField = errors.New("unknown configuration field")
	// ErrValidation means field or cross-section validation failed.
	ErrValidation = errors.New("configuration validation failed")
	// ErrSectionNotFound means the requested section is absent.
	ErrSectionNotFound = errors.New("configuration section not found")
	// ErrSnapshot means a snapshot is nil, unvalidated, or from a different loader.
	ErrSnapshot = errors.New("invalid or unrelated configuration snapshot")
	// ErrStaleSnapshot means a replacement does not advance the current version.
	ErrStaleSnapshot = errors.New("configuration snapshot version is stale")
	// ErrReload means a participant failed to prepare a reload.
	ErrReload = errors.New("configuration reload could not be prepared")
)

// Error provides safe diagnostics without including source text or raw values.
// Underlying errors remain available through errors.Is/As for explicit inspection;
// callers must not log unwrapped third-party errors, which can contain secrets.
type Error struct {
	Source string
	Path   string
	Line   int
	Column int
	Kind   error
	cause  error
	reason string
}

// Error returns a redacted message with source, field path, and source position.
func (e Error) Error() string {
	where := e.Source
	if where == "" {
		where = "configuration"
	}
	if e.Line > 0 {
		where += fmt.Sprintf(":%d:%d", e.Line, e.Column)
	}
	if e.Path != "" {
		where += " [" + e.Path + "]"
	}
	message := where + ": " + e.Kind.Error()
	if e.reason != "" {
		message += ": " + e.reason
	}
	return message
}

// GoString keeps Go-syntax formatting from revealing the underlying error.
func (e Error) GoString() string { return e.Error() }

// Unwrap preserves both the stable category and the original error chain.
func (e Error) Unwrap() []error {
	if e.cause == nil {
		return []error{e.Kind}
	}
	return []error{e.Kind, e.cause}
}

// FieldError identifies a validation rule. Field is section-relative for
// Validatable.Validate, and fully qualified for cross-section validators.
// Reason must be static explanatory text; never put a configuration value in it.
type FieldError struct {
	Field  string
	Reason string
}

// Error describes the field rule without accessing configuration values.
func (e *FieldError) Error() string { return e.Field + ": " + e.Reason }

func failure(kind error, source, path string, cause error) *Error {
	return &Error{Kind: kind, Source: source, Path: path, cause: cause}
}
