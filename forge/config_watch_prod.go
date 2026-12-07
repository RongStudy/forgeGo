//go:build !dev

package forge

import "context"

// RegisterConfigWatcher returns ErrDevelopmentFeatureUnavailable in this build.
func (*App) RegisterConfigWatcher(ConfigWatchStarter) error { return ErrDevelopmentFeatureUnavailable }

// ReloadConfig returns ErrDevelopmentFeatureUnavailable in this build.
func (*App) ReloadConfig(context.Context) error { return ErrDevelopmentFeatureUnavailable }
