# Development watcher

`forge/dev`, `app.config_watch`, `App.RegisterConfigWatcher`, `App.ReloadConfig`,
and `forge.ConfigWatchStarter` were experimental in `v1.0.0`. The stability
commitment begins with the release that ships these changes.
[Compatibility policy](../../docs/OPERATIONS.md#版本和兼容性)

In a `//go:build dev` file, import `forge/dev` and call
`dev.Enable(app, dev.WatchOptions{...})` after New and before Start. The app
must select `development`; `app.config_watch=true` requires explicit Enable.
The production version returns ErrDevelopmentFeatureUnavailable. Never publish
a dev build. Air handles source changes independently and is not a dependency.

Set Files to watch individual non-hidden `.toml` targets via their parents;
set Dirs to watch all allowed TOML files in existing directories. Combine them as
needed. Recursive is opt-in and registers new child directories. Debounce is
300ms by default. With empty targets, Enable uses directories represented by
loaded files; supply explicit targets for an initially empty configuration.
fsnotify catches atomic replacements. For explicit Files, the watcher also
observes the parent directory's replacement from its enclosing directory.
BSD/macOS kqueue builds reconcile
target metadata every 175ms to handle lost native replacement events.
On event queue overflow, the watcher rebuilds missing directory subscriptions
from the configured targets before reloading, including recursive directories.

Every event reloads all config layers, then validates and prepares changes.
Invalid or missing previously loaded files, changes requiring a restart, and
failed Prepare retain the prior snapshot and live resources. Logger min_level
is dynamic; other adapter settings are static. Opt business-only sections in via
`forge.WithDynamicSections`, or implement `config.ReloadParticipant` in an
active module. Configure an OnError callback for observability, without logging
unwrapped errors or calling App lifecycle functions from the callback.

The App cancels in-flight configuration reloads before waiting for the lifecycle
lock, then closes the watcher before its modules. Active HTTP requests are not
cancelled just to stop a reload. For an explicitly standalone
`Watch(ctx, options, reload)` validate configuration first, honor cancellation
in callbacks, and Close yourself. `Close` cancels callbacks, closes fsnotify
and waits for the watcher goroutine, and can be called repeatedly.
`CloseContext` (used by Forge shutdown) bounds that wait if a callback is
already blocked in external I/O; cancellation still prevents new reloads.
