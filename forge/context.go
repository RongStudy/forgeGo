package forge

import (
	"context"
	"time"
)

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

// App returns the application associated with this request or task.
func (c Context) App() *App { return c.app }

// WithTimeout derives a Context with a deadline while retaining the App.
// Call cancel when the operation finishes to release the timer.
func (c Context) WithTimeout(timeout time.Duration) (Context, context.CancelFunc) {
	child, cancel := context.WithTimeout(c.Context, timeout)
	return c.app.Context(child), cancel
}
