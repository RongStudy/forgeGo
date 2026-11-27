//go:build !dev

package dev

import (
	"context"

	"github.com/RongStudy/forgeGo/forge"
)

// Enable rejects watch requests when compiled without the dev tag.
func Enable(*forge.App, WatchOptions) error { return ErrDevelopmentFeatureUnavailable }

// Watch rejects watch requests without opening files or creating goroutines.
func Watch(context.Context, WatchOptions, ReloadFunc) (*Watcher, error) {
	return nil, ErrDevelopmentFeatureUnavailable
}
