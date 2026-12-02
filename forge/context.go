package forge

import (
	"context"
	"time"
)

type appContextKey struct{}

// Context carries an App alongside the standard Context. Use App.Context at
// request or task boundaries. It can be passed to APIs accepting context.Context.
type Context struct {
	context.Context
	app *App
}

// Context binds a parent context to this App. The parent supplies its values,
// cancellation and deadline.
func (a *App) Context(parent context.Context) Context {
	return Context{Context: parent, app: a}
}

// FromContext adds Forge logging methods to parent using its App binding.
// Forge HTTP entry points and module lifecycle contexts bind their App. Log methods
// on an unbound context discard events.
func FromContext(parent context.Context) Context {
	if ctx, ok := parent.(Context); ok {
		return ctx
	}
	app, _ := parent.Value(appContextKey{}).(*App)
	return Context{Context: parent, app: app}
}

// App returns the application associated with this request or task, or nil if unbound.
func (c Context) App() *App { return c.app }

// Value exposes the App binding to Forge logging and preserves parent values.
func (c Context) Value(key any) any {
	if _, ok := key.(appContextKey); ok {
		return c.app
	}
	return c.Context.Value(key)
}

// WithTimeout derives a Context with a deadline while retaining the App.
// Call cancel when the operation finishes to release the timer.
func (c Context) WithTimeout(timeout time.Duration) (Context, context.CancelFunc) {
	child, cancel := context.WithTimeout(c.Context, timeout)
	return Context{Context: child, app: c.app}, cancel
}
