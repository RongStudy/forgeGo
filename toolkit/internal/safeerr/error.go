// Package safeerr preserves original error chains without logging their text.
package safeerr

// Error exposes a static operation description only. Original causes may
// contain credentials; explicitly unwrapped causes must never be logged.
type Error struct {
	Op    string
	cause error
}

// Wrap retains cause for errors.Is/As; op must be static, non-sensitive text.
func Wrap(op string, cause error) error {
	if cause == nil {
		return nil
	}
	return Error{op, cause}
}

// Error returns the safe operation description.
func (e Error) Error() string { return e.Op + ": operation failed (details redacted)" }

// GoString also masks the error during Go-syntax formatting.
func (e Error) GoString() string { return e.Error() }

// Unwrap permits explicit classification without changing diagnostic output.
func (e Error) Unwrap() error { return e.cause }
