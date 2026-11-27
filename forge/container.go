package forge

import (
	"context"
	"fmt"
	"log/slog"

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
	a.mu.RLock()
	log := a.log
	a.mu.RUnlock()
	if log != nil {
		log(ctx, level, message, attrs...)
		return
	}
	ids := logcontext.From(ctx)
	if ids.Request != "" {
		attrs = append(attrs, slog.String("request_id", ids.Request))
	}
	if ids.Trace != "" {
		attrs = append(attrs, slog.String("trace_id", ids.Trace))
	}
	if ids.Span != "" {
		attrs = append(attrs, slog.String("span_id", ids.Span))
	}
	a.fallback.LogAttrs(ctx, level, message, attrs...)
}
