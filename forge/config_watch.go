package forge

import (
	"context"
	"io"
)

// ConfigWatchStarter connects a cancellable development watcher to App lifetime.
// Its Close must cancel any in-flight reload and wait for it to exit. The starter
// runs during Start and must not call App lifecycle/reload methods synchronously.
// A watcher may implement CloseContext to honor the application's shutdown deadline.
type ConfigWatchStarter func(context.Context) (io.Closer, error)
