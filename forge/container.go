package forge

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/logcontext"
)

// EventLogger bridges application diagnostics to an optional Logger module.
type EventLogger func(context.Context, slog.Level, string, ...slog.Attr)

// Provide publishes a resource during Init using its module's name as key.
// The native resource remains owned by that module. No reflection injection.
func (a *App) Provide(name string, value any) error {
	if isNil(value) {
		return fmt.Errorf("%w: %s", ErrResourceUnavailable, name)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.moduleStatus(name); err != nil {
		return err
	}
	if a.state != StateInitializing {
		return ErrAppNotRunning
	}
	if _, exists := a.resources[name]; exists {
		return fmt.Errorf("%w: %s resource", ErrModuleDuplicate, name)
	}
	a.resources[name] = value
	return nil
}

// Resource reads an already initialized module's value. Consumers must not
// close resources owned by a module, and must stop using them after shutdown.
func (a *App) Resource(name string) (any, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if err := a.moduleStatus(name); err != nil {
		return nil, err
	}
	if value, ok := a.resources[name]; ok {
		return value, nil
	}
	return nil, fmt.Errorf("%w: %s", ErrResourceUnavailable, name)
}

// Get returns a typed resource, failing explicitly rather than returning a nil
// value as success when an adapter is unavailable or incompatible.
func Get[T any](a *App, name string) (T, error) {
	var zero T
	value, err := a.Resource(name)
	if err != nil {
		return zero, err
	}
	typed, ok := value.(T)
	if !ok {
		return zero, fmt.Errorf("%w: %s has different type", ErrResourceUnavailable, name)
	}
	return typed, nil
}
func (a *App) moduleStatus(name string) error {
	e := a.byName[name]
	if e == nil {
		return fmt.Errorf("%w: %s", ErrModuleNotRegistered, name)
	}
	if !e.enabled {
		return fmt.Errorf("%w: %s", ErrModuleDisabled, name)
	}
	return nil
}

// SetEventLogger installs a diagnostic bridge during Init. It never creates
// a global logger. Passing nil reverts to the instance-local fallback.
func (a *App) SetEventLogger(log EventLogger) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state != StateInitializing {
		return ErrAppNotRunning
	}
	a.log = log
	return nil
}

// Log writes an application event. Callers must not include sensitive values.
func (a *App) Log(ctx context.Context, level slog.Level, message string, attrs ...slog.Attr) {
	a.logEvent(ctx, level, message, attrs)
}

// The public App and Context logging methods share this call depth so logging
// adapters can report their caller consistently.
func (a *App) logEvent(ctx context.Context, level slog.Level, message string, attrs []slog.Attr) {
	if a == nil {
		return // FromContext was called with an unbound context.
	}
	a.mu.RLock()
	log := a.log
	a.mu.RUnlock()
	if log != nil {
		log(ctx, level, message, attrs...)
		return
	}
	if ctx == nil {
		ctx = context.Background() // Match slog.Logger.LogAttrs for a nil context.
	}
	handler := a.fallback.Handler()
	if !handler.Enabled(ctx, level) {
		return
	}
	var pcs [1]uintptr
	runtime.Callers(3, pcs[:]) // Callers, logEvent, and the public log method.
	record := slog.NewRecord(time.Now(), level, message, pcs[0])
	record.AddAttrs(attrs...)
	ids := logcontext.From(ctx)
	if ids.Request != "" {
		record.AddAttrs(slog.String("request_id", ids.Request))
	}
	if ids.Trace != "" {
		record.AddAttrs(slog.String("trace_id", ids.Trace))
	}
	if ids.Span != "" {
		record.AddAttrs(slog.String("span_id", ids.Span))
	}
	_ = handler.Handle(ctx, record)
}
