// Package logger provides structured Zap logging with a distinct TRACE level,
// atomic thresholds and synchronous, completely closeable rotating files.
package logger

import (
	"errors"
	"strings"
)

// Level orders events by severity. Events are emitted when event >= minimum.
type Level int8

const (
	// TraceLevel is more verbose than DebugLevel.
	TraceLevel Level = iota - 2
	// DebugLevel records debugging events.
	DebugLevel
	// InfoLevel records ordinary operational events.
	InfoLevel
	// WarnLevel records warnings.
	WarnLevel
	// ErrorLevel records failures.
	ErrorLevel
	// DPanicLevel records diagnostic failures without panicking.
	DPanicLevel
	// PanicLevel records severe failures without panicking.
	PanicLevel
	// FatalLevel records fatal failures without exiting the process.
	FatalLevel
)

// ErrLevel denotes an unsupported severity.
var ErrLevel = errors.New("invalid log level")

// ParseLevel parses one supported case-insensitive level name.
func ParseLevel(s string) (Level, error) {
	switch strings.ToLower(s) {
	case "trace":
		return TraceLevel, nil
	case "debug":
		return DebugLevel, nil
	case "info":
		return InfoLevel, nil
	case "warn":
		return WarnLevel, nil
	case "error":
		return ErrorLevel, nil
	case "dpanic":
		return DPanicLevel, nil
	case "panic":
		return PanicLevel, nil
	case "fatal":
		return FatalLevel, nil
	}
	return InfoLevel, ErrLevel
}

// String returns the uppercase severity name.
func (l Level) String() string {
	if !l.valid() {
		return "INVALID"
	}
	return [...]string{"TRACE", "DEBUG", "INFO", "WARN", "ERROR", "DPANIC", "PANIC", "FATAL"}[int(l)+2]
}
func (l Level) valid() bool { return l >= TraceLevel && l <= FatalLevel }
