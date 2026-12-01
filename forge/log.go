package forge

import (
	"context"
	"log/slog"
)

// Additional slog levels used by the App logger and supported by its bridge.
const (
	LevelTrace  slog.Level = -2
	LevelDPanic slog.Level = 12
	LevelPanic  slog.Level = 16
	LevelFatal  slog.Level = 20
)

func labelExtraLevels(groups []string, attr slog.Attr) slog.Attr {
	if len(groups) != 0 || attr.Key != slog.LevelKey {
		return attr
	}
	level, _ := attr.Value.Any().(slog.Level)
	switch level {
	case LevelTrace:
		return slog.String(attr.Key, "TRACE")
	case LevelDPanic:
		return slog.String(attr.Key, "DPANIC")
	case LevelPanic:
		return slog.String(attr.Key, "PANIC")
	case LevelFatal:
		return slog.String(attr.Key, "FATAL")
	default:
		return attr
	}
}

// Debug emits a debugging event with correlation IDs from ctx.
func (a *App) Debug(ctx context.Context, message string, attrs ...slog.Attr) {
	a.logEvent(ctx, slog.LevelDebug, message, attrs)
}

// Trace emits a trace event with correlation IDs from ctx.
func (a *App) Trace(ctx context.Context, message string, attrs ...slog.Attr) {
	a.logEvent(ctx, LevelTrace, message, attrs)
}

// Info emits an informational event with correlation IDs from ctx.
func (a *App) Info(ctx context.Context, message string, attrs ...slog.Attr) {
	a.logEvent(ctx, slog.LevelInfo, message, attrs)
}

// Warn emits a warning with correlation IDs from ctx.
func (a *App) Warn(ctx context.Context, message string, attrs ...slog.Attr) {
	a.logEvent(ctx, slog.LevelWarn, message, attrs)
}

// Error emits an error event with correlation IDs from ctx.
func (a *App) Error(ctx context.Context, message string, attrs ...slog.Attr) {
	a.logEvent(ctx, slog.LevelError, message, attrs)
}

// DPanic emits a diagnostic failure with correlation IDs from ctx and returns normally.
func (a *App) DPanic(ctx context.Context, message string, attrs ...slog.Attr) {
	a.logEvent(ctx, LevelDPanic, message, attrs)
}

// Panic emits a severe failure with correlation IDs from ctx and returns normally.
func (a *App) Panic(ctx context.Context, message string, attrs ...slog.Attr) {
	a.logEvent(ctx, LevelPanic, message, attrs)
}

// Fatal emits a fatal failure with correlation IDs from ctx and returns normally.
func (a *App) Fatal(ctx context.Context, message string, attrs ...slog.Attr) {
	a.logEvent(ctx, LevelFatal, message, attrs)
}

// Debug emits a debugging event with the Context's correlation IDs.
func (c Context) Debug(message string, attrs ...slog.Attr) {
	c.app.logEvent(c, slog.LevelDebug, message, attrs)
}

// Trace emits a trace event with the Context's correlation IDs.
func (c Context) Trace(message string, attrs ...slog.Attr) {
	c.app.logEvent(c, LevelTrace, message, attrs)
}

// Info emits an informational event with the Context's correlation IDs.
func (c Context) Info(message string, attrs ...slog.Attr) {
	c.app.logEvent(c, slog.LevelInfo, message, attrs)
}

// Warn emits a warning with the Context's correlation IDs.
func (c Context) Warn(message string, attrs ...slog.Attr) {
	c.app.logEvent(c, slog.LevelWarn, message, attrs)
}

// Error emits an error event with the Context's correlation IDs.
func (c Context) Error(message string, attrs ...slog.Attr) {
	c.app.logEvent(c, slog.LevelError, message, attrs)
}

// DPanic emits a diagnostic failure and returns normally.
func (c Context) DPanic(message string, attrs ...slog.Attr) {
	c.app.logEvent(c, LevelDPanic, message, attrs)
}

// Panic emits a severe failure and returns normally.
func (c Context) Panic(message string, attrs ...slog.Attr) {
	c.app.logEvent(c, LevelPanic, message, attrs)
}

// Fatal emits a fatal failure and returns normally.
func (c Context) Fatal(message string, attrs ...slog.Attr) {
	c.app.logEvent(c, LevelFatal, message, attrs)
}
