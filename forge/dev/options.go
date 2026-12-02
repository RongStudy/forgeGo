// Package dev offers opt-in development-only configuration watching. Production
// builds expose a stub and do not import fsnotify or start background tasks.
//
// The watcher API is experimental and may change between minor releases.
package dev

import (
	"context"
	"time"

	"github.com/RongStudy/forgeGo/forge"
)

// ErrDevelopmentFeatureUnavailable indicates the current build/environment
// cannot perform development file watching.
var ErrDevelopmentFeatureUnavailable = forge.ErrDevelopmentFeatureUnavailable

// WatchOptions describes configuration-only watch targets. Directories are not
// recursive by default. Debounce defaults to 300ms. An empty target set in
// Enable uses the directories of already loaded configuration files. kqueue
// platforms additionally reconcile file identity and metadata inside the watcher.
type WatchOptions struct {
	Files     []string
	Dirs      []string
	Recursive bool
	Debounce  time.Duration
	// OnError receives watcher/reload errors. It must be quick, sanitize any
	// unwrapped errors, and must not call Close or App lifecycle methods.
	OnError   func(error)
	namedDirs []string
}

// Watcher owns one watcher and all its background work. Close must be called
// when no App owns it, and can be safely repeated.
type Watcher struct {
	stop func(context.Context) error
	done <-chan struct{}
}

// Close cancels reload callbacks, closes filesystem handles, and waits for exit.
func (w *Watcher) Close() error {
	return w.CloseContext(context.Background())
}

// CloseContext cancels the watcher and waits for its existing goroutine up to
// ctx's deadline. A callback already blocked in external I/O may finish later.
func (w *Watcher) CloseContext(ctx context.Context) error {
	if w == nil || w.stop == nil {
		return nil
	}
	return w.stop(ctx)
}

// Done closes after watching and all callbacks have ended.
func (w *Watcher) Done() <-chan struct{} { return w.done }

// ReloadFunc reloads the whole configuration in response to a debounced change.
// It must honor ctx cancellation and never call Close on its own watcher.
type ReloadFunc func(context.Context) error
