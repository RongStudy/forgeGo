//go:build !dev

package forge

import "context"

// RegisterConfigWatcher is experimental and unavailable in this production build.
func (*App) RegisterConfigWatcher(ConfigWatchStarter) error { return ErrDevelopmentFeatureUnavailable }

// ReloadConfig is experimental and unavailable in this production build.
func (*App) ReloadConfig(context.Context) error { return ErrDevelopmentFeatureUnavailable }
