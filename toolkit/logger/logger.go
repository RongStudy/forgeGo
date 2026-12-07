package logger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/logcontext"
	"github.com/RongStudy/forgeGo/toolkit/logger/internal/rotatewriter"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// Field retains the complete native Zap field API.
type Field = zap.Field

// ErrClosed denotes a logger that has already been closed.
var ErrClosed = errors.New("logger is closed")

type state struct {
	mu       sync.Mutex // protects file admission and ownership, never held during I/O
	level    atomic.Int32
	closed   atomic.Bool
	writer   ownedOutput
	active   int
	done     chan struct{}
	closeErr error
	enabled  bool
}

type ownedOutput interface {
	zapcore.WriteSyncer
	io.Closer
}

// Logger owns shared output resources. With and Named derive children sharing
// level/lifecycle; only the owner should Close. Logging after Close is a no-op.
type Logger struct {
	raw     *zap.Logger
	wrapped *zap.Logger
	state   *state
}
type options struct{ stdout, stderr io.Writer }

// Option customizes borrowed output streams, which Logger never closes.
type Option func(*options)

// WithOutput supplies borrowed stdout/stderr streams (primarily for embedding/tests).
func WithOutput(stdout, stderr io.Writer) Option {
	return func(o *options) {
		if stdout != nil {
			o.stdout = stdout
		}
		if stderr != nil {
			o.stderr = stderr
		}
	}
}

type nonTerminatingHook struct{}

func (nonTerminatingHook) OnWrite(*zapcore.CheckedEntry, []zapcore.Field) {}

// New constructs output resources without launching goroutines. Disabled
// configuration creates no files and emits no events. Fatal/Panic only log,
// including through Raw; application control flow belongs to the caller.
func New(cfg Config, opts ...Option) (*Logger, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	o := options{os.Stdout, os.Stderr}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	s := &state{enabled: cfg.Enabled, done: make(chan struct{})}
	s.level.Store(int32(InfoLevel))
	l := &Logger{state: s}
	var inner zapcore.Core = zapcore.NewNopCore()
	if cfg.Enabled {
		level, _ := ParseLevel(cfg.MinLevel)
		s.level.Store(int32(level))
		var sinks []zapcore.WriteSyncer
		if cfg.Output == "stdout" || cfg.Output == "both" {
			sinks = append(sinks, zapcore.Lock(borrowedSink{o.stdout, s}))
		}
		if cfg.Output == "stderr" {
			sinks = append(sinks, zapcore.Lock(borrowedSink{o.stderr, s}))
		}
		if cfg.Output == "file" || cfg.Output == "both" {
			w, err := rotatewriter.New(rotatewriter.Config{Filename: cfg.File.Filename, MaxSize: int64(cfg.File.MaxSizeMB) * 1024 * 1024, MaxBackups: cfg.File.MaxBackups, MaxAge: cfg.File.MaxAgeDays, Compress: cfg.File.Compress, LocalTime: cfg.File.LocalTime})
			if err != nil {
				return nil, err
			}
			s.writer = w
			// Borrowed-stream serialization must not block writes or Sync on
			// the owned file. Finish file writes before the borrowed write.
			sinks = append([]zapcore.WriteSyncer{ownedSink{s}}, sinks...)
		}
		loc := time.UTC
		if cfg.Timezone != "" {
			loc, _ = time.LoadLocation(cfg.Timezone)
		}
		layout := cfg.TimeFormat
		if layout == "" {
			layout = time.RFC3339Nano
		}
		encCfg := zapcore.EncoderConfig{TimeKey: "timestamp", LevelKey: "level", MessageKey: "message", NameKey: "logger", CallerKey: "caller", StacktraceKey: "stack", EncodeLevel: func(v zapcore.Level, e zapcore.PrimitiveArrayEncoder) { e.AppendString(fromZapLevel(v).String()) }, EncodeTime: func(t time.Time, e zapcore.PrimitiveArrayEncoder) { e.AppendString(t.In(loc).Format(layout)) }, EncodeDuration: zapcore.StringDurationEncoder, EncodeCaller: zapcore.ShortCallerEncoder}
		var enc zapcore.Encoder = zapcore.NewJSONEncoder(encCfg)
		if cfg.Format == "console" {
			enc = zapcore.NewConsoleEncoder(encCfg)
		}
		inner = zapcore.NewCore(enc, zapcore.NewMultiWriteSyncer(sinks...), zap.LevelEnablerFunc(func(zapcore.Level) bool { return true }))
	}
	zopts := []zap.Option{zap.WithFatalHook(nonTerminatingHook{}), zap.WithPanicHook(nonTerminatingHook{})}
	if cfg.Caller {
		zopts = append(zopts, zap.AddCaller())
	}
	if cfg.Enabled && cfg.StacktraceLevel != "" && cfg.StacktraceLevel != "none" {
		level, _ := ParseLevel(cfg.StacktraceLevel)
		zopts = append(zopts, zap.AddStacktrace(zap.LevelEnablerFunc(func(v zapcore.Level) bool { return fromZapLevel(v) >= level })))
	}
	l.setRaw(zap.New(&guardCore{inner: inner, state: s}, zopts...))
	return l, nil
}

func (l *Logger) setRaw(raw *zap.Logger) {
	l.raw = raw
	l.wrapped = raw.WithOptions(zap.AddCallerSkip(2))
}

// Enabled reports whether a severity would be emitted now.
func (l *Logger) Enabled(v Level) bool {
	return v.valid() && l.state.enabled && !l.state.closed.Load() && int32(v) >= l.state.level.Load()
}

// MinLevel returns the current minimum severity.
func (l *Logger) MinLevel() Level { return Level(l.state.level.Load()) }

// SetMinLevel atomically changes the threshold for all derived loggers.
func (l *Logger) SetMinLevel(v Level) error {
	if !v.valid() {
		return ErrLevel
	}
	l.state.mu.Lock()
	defer l.state.mu.Unlock()
	if l.state.closed.Load() {
		return ErrClosed
	}
	l.state.level.Store(int32(v))
	return nil
}
func (l *Logger) log(v Level, msg string, fields ...Field) {
	if !l.Enabled(v) {
		return
	}
	l.wrapped.Log(v.zapLevel(), msg, fields...)
}

// LogContext logs a chosen level and attaches correlation IDs from ctx.
func (l *Logger) LogContext(ctx context.Context, v Level, msg string, fields ...Field) {
	l.logContext(ctx, v, msg, fields)
}

func (l *Logger) logContext(ctx context.Context, v Level, msg string, fields []Field) {
	if !l.Enabled(v) {
		return
	}
	var correlation [3]Field
	ids := contextFields(ctx, correlation[:0])
	if len(ids) != 0 {
		fields = append(ids[:len(ids):len(ids)], fields...)
	}
	l.wrapped.Log(v.zapLevel(), msg, fields...)
}

// DebugContext records a DEBUG event with correlation IDs.
func (l *Logger) DebugContext(ctx context.Context, msg string, fields ...Field) {
	l.logContext(ctx, DebugLevel, msg, fields)
}

// TraceContext records a TRACE event with correlation IDs.
func (l *Logger) TraceContext(ctx context.Context, msg string, fields ...Field) {
	l.logContext(ctx, TraceLevel, msg, fields)
}

// InfoContext records an INFO event with correlation IDs.
func (l *Logger) InfoContext(ctx context.Context, msg string, fields ...Field) {
	l.logContext(ctx, InfoLevel, msg, fields)
}

// WarnContext records a WARN event with correlation IDs.
func (l *Logger) WarnContext(ctx context.Context, msg string, fields ...Field) {
	l.logContext(ctx, WarnLevel, msg, fields)
}

// ErrorContext records an ERROR event with correlation IDs.
func (l *Logger) ErrorContext(ctx context.Context, msg string, fields ...Field) {
	l.logContext(ctx, ErrorLevel, msg, fields)
}

// DPanicContext records a DPANIC event with correlation IDs.
func (l *Logger) DPanicContext(ctx context.Context, msg string, fields ...Field) {
	l.logContext(ctx, DPanicLevel, msg, fields)
}

// PanicContext records a PANIC event with correlation IDs without panicking.
func (l *Logger) PanicContext(ctx context.Context, msg string, fields ...Field) {
	l.logContext(ctx, PanicLevel, msg, fields)
}

// FatalContext records a FATAL event with correlation IDs without exiting.
func (l *Logger) FatalContext(ctx context.Context, msg string, fields ...Field) {
	l.logContext(ctx, FatalLevel, msg, fields)
}

// Trace records a TRACE event.
func (l *Logger) Trace(m string, f ...Field) { l.log(TraceLevel, m, f...) }

// Debug records a DEBUG event.
func (l *Logger) Debug(m string, f ...Field) { l.log(DebugLevel, m, f...) }

// Info records an INFO event.
func (l *Logger) Info(m string, f ...Field) { l.log(InfoLevel, m, f...) }

// Warn records a WARN event.
func (l *Logger) Warn(m string, f ...Field) { l.log(WarnLevel, m, f...) }

// Error records an ERROR event.
func (l *Logger) Error(m string, f ...Field) { l.log(ErrorLevel, m, f...) }

// DPanic records an event without altering control flow.
func (l *Logger) DPanic(m string, f ...Field) { l.log(DPanicLevel, m, f...) }

// Panic records an event without panicking.
func (l *Logger) Panic(m string, f ...Field) { l.log(PanicLevel, m, f...) }

// Fatal records an event without exiting or terminating the caller's goroutine.
func (l *Logger) Fatal(m string, f ...Field) { l.log(FatalLevel, m, f...) }

// Lazy constructs expensive fields only if a level is enabled.
func (l *Logger) Lazy(v Level, m string, fields func() []Field) {
	if l.Enabled(v) {
		l.log(v, m, fields()...)
	}
}

// With derives a logger sharing outputs, level, and close state.
func (l *Logger) With(fields ...Field) *Logger {
	derived := *l
	derived.setRaw(l.raw.With(fields...))
	return &derived
}

// Named derives a named logger sharing ownership with its parent.
func (l *Logger) Named(name string) *Logger {
	derived := *l
	derived.setRaw(l.raw.Named(name))
	return &derived
}

// WithCallerSkip derives a logger that skips additional frames when recording
// callers and stacks. Use it when adapting Logger behind another logging API.
func (l *Logger) WithCallerSkip(skip int) *Logger {
	derived := *l
	derived.setRaw(l.raw.WithOptions(zap.AddCallerSkip(skip)))
	return &derived
}

// Raw exposes native Zap logging; its fatal and panic hooks are non-terminating.
// Do not replace hooks or close externally owned output resources.
func (l *Logger) Raw() *zap.Logger { return l.raw }

// Sync flushes owned output; borrowed console streams have no Sync/Close calls.
func (l *Logger) Sync() error { return l.raw.Sync() }

// Close is idempotent, flushes/closes owned files and returns maintenance errors.
func (l *Logger) Close() error {
	return l.CloseContext(context.Background())
}

// CloseContext rejects new log entries and waits for owned file cleanup, up to
// ctx's deadline. It never waits for or closes borrowed streams. Already
// admitted owned I/O completes and releases the file even if ctx expires;
// calling Close again can observe its final cleanup error.
func (l *Logger) CloseContext(ctx context.Context) error {
	s := l.state
	s.mu.Lock()
	finish := !s.closed.Swap(true) && s.active == 0
	s.mu.Unlock()
	if finish {
		if s.writer != nil && ctx.Done() != nil {
			// fsync cannot be interrupted portably. This one-shot task owns
			// only file finalization, not a lock wait or a borrowed Writer.
			go s.finishClose()
		} else {
			s.finishClose()
		}
	}
	select {
	case <-s.done:
		return s.closeErr
	default:
	}
	select {
	case <-s.done:
		return s.closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *state) finishClose() {
	if s.writer != nil {
		s.closeErr = s.writer.Close()
	}
	close(s.done)
}

type borrowedSink struct {
	io.Writer
	state *state
}

func (s borrowedSink) Write(p []byte) (int, error) {
	if s.state.closed.Load() {
		return len(p), nil
	}
	return s.Writer.Write(p)
}

func (borrowedSink) Sync() error { return nil }

type ownedSink struct{ state *state }

func (s ownedSink) begin() bool {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	if s.state.closed.Load() {
		return false
	}
	s.state.active++
	return true
}

func (s ownedSink) end() {
	s.state.mu.Lock()
	s.state.active--
	finish := s.state.active == 0 && s.state.closed.Load()
	s.state.mu.Unlock()
	if finish {
		s.state.finishClose()
	}
}

func (s ownedSink) Write(p []byte) (int, error) {
	if !s.begin() {
		return len(p), nil
	}
	defer s.end()
	return s.state.writer.Write(p)
}

func (s ownedSink) Sync() error {
	if !s.begin() {
		return nil
	}
	defer s.end()
	return s.state.writer.Sync()
}

type guardCore struct {
	inner           zapcore.Core
	state           *state
	hiddenNamespace bool
}

func (c *guardCore) Enabled(v zapcore.Level) bool {
	level := fromZapLevel(v)
	return level.valid() && c.state.enabled && !c.state.closed.Load() && int32(level) >= c.state.level.Load()
}
func (c *guardCore) With(f []zapcore.Field) zapcore.Core {
	if !c.state.enabled || c.state.closed.Load() || c.hiddenNamespace {
		return c
	}
	fields, hidden := safeFields(f)
	return &guardCore{inner: c.inner.With(fields), state: c.state, hiddenNamespace: hidden}
}
func (c *guardCore) Check(e zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if c.Enabled(e.Level) {
		return ce.AddCore(e, c)
	}
	return ce
}
func (c *guardCore) Write(e zapcore.Entry, f []zapcore.Field) error {
	if c.state.closed.Load() {
		return nil
	}
	if c.hiddenNamespace {
		return c.inner.Write(e, nil)
	}
	fields, _ := safeFields(f)
	return c.inner.Write(e, fields)
}
func (c *guardCore) Sync() error {
	if c.state.closed.Load() {
		return nil
	}
	return c.inner.Sync()
}

func safeFields(fields []zapcore.Field) ([]zapcore.Field, bool) {
	result := make([]zapcore.Field, 0, len(fields))
	for _, field := range fields {
		if field.Type == zapcore.NamespaceType {
			if sensitive(field.Key) {
				return append(result, zap.String(field.Key, "[REDACTED]")), true
			}
			result = append(result, field)
			continue
		}
		enc := zapcore.NewMapObjectEncoder()
		field.AddTo(enc)
		keys := make([]string, 0, len(enc.Fields))
		for key := range enc.Fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			value := enc.Fields[key]
			if sensitive(key) {
				value = "[REDACTED]"
			} else {
				value = redact(value)
			}
			result = append(result, safeField(key, value))
		}
	}
	return result, false
}

// safeField re-encodes redacted containers through zap's typed encoders so
// time.Time elements, including inside arrays and nested objects, use the
// configured EncodeTime instead of reflection (fixed RFC3339 in UTC).
func safeField(key string, value any) zapcore.Field {
	switch x := value.(type) {
	case []any:
		return zap.Array(key, safeArray(x))
	case map[string]any:
		return zap.Object(key, safeObject(x))
	}
	return zap.Any(key, value)
}

type safeArray []any

func (a safeArray) MarshalLogArray(enc zapcore.ArrayEncoder) error {
	for _, item := range a {
		switch x := item.(type) {
		case time.Time:
			enc.AppendTime(x)
		case []any:
			if err := enc.AppendArray(safeArray(x)); err != nil {
				return err
			}
		case map[string]any:
			if err := enc.AppendObject(safeObject(x)); err != nil {
				return err
			}
		default:
			if err := enc.AppendReflected(item); err != nil {
				return err
			}
		}
	}
	return nil
}

type safeObject map[string]any

func (o safeObject) MarshalLogObject(enc zapcore.ObjectEncoder) error {
	keys := make([]string, 0, len(o))
	for key := range o {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		safeField(key, o[key]).AddTo(enc)
	}
	return nil
}

func sensitive(key string) bool {
	k := strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(key))
	for _, part := range []string{"password", "passwd", "secret", "token", "cookie", "authorization", "dsn", "privatekey", "apikey", "credential"} {
		if strings.Contains(k, part) {
			return true
		}
	}
	return k == "pwd"
}

type redactionVisit struct {
	kind reflect.Kind
	ptr  uintptr
	len  int
}

func redact(v any) any {
	return redactValue(v, 0, make(map[redactionVisit]bool))
}

func redactValue(v any, depth int, path map[redactionVisit]bool) any {
	if depth >= 64 {
		return "[UNENCODABLE]"
	}
	var visit redactionVisit
	switch x := v.(type) {
	case map[string]any:
		visit = redactionVisit{reflect.Map, reflect.ValueOf(x).Pointer(), len(x)}
	case []any:
		visit = redactionVisit{reflect.Slice, reflect.ValueOf(x).Pointer(), len(x)}
	}
	if visit.ptr != 0 {
		if path[visit] {
			return "[UNENCODABLE]"
		}
		path[visit] = true
		defer delete(path, visit)
	}
	switch x := v.(type) {
	case map[string]any:
		r := make(map[string]any, len(x))
		for k, v := range x {
			if sensitive(k) {
				r[k] = "[REDACTED]"
			} else {
				r[k] = redactValue(v, depth+1, path)
			}
		}
		return r
	case []any:
		r := make([]any, len(x))
		for i, v := range x {
			r[i] = redactValue(v, depth+1, path)
		}
		return r
	case time.Time:
		// Keep the typed value so zap re-encodes it with the configured
		// EncodeTime instead of a JSON round-trip (fixed RFC3339).
		return x
	case []time.Time:
		items := make([]any, len(x))
		for i, item := range x {
			items[i] = item
		}
		return items
	default:
		if v == nil {
			return nil
		}
		switch reflect.TypeOf(v).Kind() {
		case reflect.Map, reflect.Struct, reflect.Pointer, reflect.Array, reflect.Slice:
			b, err := json.Marshal(v)
			if err != nil {
				return "[UNENCODABLE]"
			}
			var normalized any
			d := json.NewDecoder(bytes.NewReader(b))
			d.UseNumber()
			if d.Decode(&normalized) != nil {
				return "[UNENCODABLE]"
			}
			return redactValue(normalized, depth+1, path)
		}
		return v
	}
}

// WithIDs attaches explicit correlation identifiers to a context.
func WithIDs(ctx context.Context, request, trace, span string) context.Context {
	return logcontext.WithIDs(ctx, logcontext.IDs{Request: request, Trace: trace, Span: span})
}

// WithContext derives fields for identifiers attached using WithIDs.
func (l *Logger) WithContext(ctx context.Context) *Logger {
	var fields [3]Field
	return l.With(contextFields(ctx, fields[:0])...)
}

func contextFields(ctx context.Context, f []Field) []Field {
	v := logcontext.From(ctx)
	if v.Request != "" {
		f = append(f, zap.String("request_id", v.Request))
	}
	if v.Trace != "" {
		f = append(f, zap.String("trace_id", v.Trace))
	}
	if v.Span != "" {
		f = append(f, zap.String("span_id", v.Span))
	}
	return f
}
