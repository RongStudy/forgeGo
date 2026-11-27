//go:build dev

package dev

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"slices"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/toolkit/config"
)

// Enable registers a dev-only App-owned watcher without starting it. It begins
// after the App has loaded validated configuration and started its modules.
// If no targets are supplied, watch the directories of files in the initial
// snapshot. Supply explicit targets to include initially empty directories.
func Enable(app *forge.App, opts WatchOptions) error {
	if app == nil || app.Config().Environment() != config.Development {
		return ErrDevelopmentFeatureUnavailable
	}
	opts.Files = append([]string(nil), opts.Files...)
	opts.Dirs = append([]string(nil), opts.Dirs...)
	opts.namedDirs = app.Config().NamedWatchDirs()
	if len(opts.Files)+len(opts.Dirs) == 0 {
		for _, file := range app.Config().Files() {
			dir := filepath.Dir(file)
			if slices.Contains(opts.namedDirs, dir) {
				continue
			}
			if !slices.Contains(opts.Dirs, dir) {
				opts.Dirs = append(opts.Dirs, dir)
			}
		}
		if len(opts.Dirs) == 0 && len(opts.namedDirs) == 0 {
			return errors.New("config watcher requires explicit targets when no files were loaded")
		}
	}
	if opts.OnError == nil {
		opts.OnError = func(err error) {
			app.Log(context.Background(), slog.LevelWarn, "configuration reload failed", slog.String("error", err.Error()))
		}
	}
	return app.RegisterConfigWatcher(func(ctx context.Context) (io.Closer, error) {
		return watch(ctx, opts, func(ctx context.Context) error {
			version := app.Config().Version()
			if err := app.ReloadConfig(ctx); err != nil {
				return err
			}
			if next := app.Config().Version(); next != version {
				app.Log(ctx, slog.LevelInfo, "configuration reloaded", slog.Uint64("version", next))
			}
			return nil
		}, true)
	})
}
