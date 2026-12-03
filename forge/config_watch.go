package forge

import (
	"context"
	"io"
)

// ConfigWatchStarter connects a cancellable development watcher to App lifetime.
// Its Close must cancel any in-flight reload and wait for it to exit. The starter
// must not call App lifecycle/reload methods synchronously during registration.
// A watcher may implement CloseContext to honor the application's shutdown deadline.
// This development API is experimental.
type ConfigWatchStarter func(context.Context) (io.Closer, error)
