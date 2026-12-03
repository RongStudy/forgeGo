//go:build dev

package forge

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/RongStudy/forgeGo/toolkit/config"
)

// RegisterConfigWatcher attaches exactly one watcher before Start. Prefer
// dev.Enable, which supplies a cancellable fsnotify implementation.
// This development API is experimental.
func (a *App) RegisterConfigWatcher(start ConfigWatchStarter) error {
	if a.Config().Environment() != config.Development || start == nil {
		return ErrDevelopmentFeatureUnavailable
	}
	select {
	case a.op <- struct{}{}:
		defer a.unlock()
	default:
		return ErrAppAlreadyRunning
	}
	if a.State() != StateNew || a.watchStart != nil {
		return ErrAppAlreadyRunning
	}
	a.watchStart = start
	return nil
}

// ReloadConfig reloads the complete configuration from disk and applies only
// explicitly supported dynamic changes. It is development-only, synchronous,
// and serialized with startup and shutdown. Failed reloads keep the old state.
// This development API is experimental.
func (a *App) ReloadConfig(ctx context.Context) error {
	if a.Config().Environment() != config.Development {
		return ErrDevelopmentFeatureUnavailable
	}
	a.mu.RLock()
	life := a.reloadCtx
	stopping := a.shutdownRequested
	a.mu.RUnlock()
	if life == nil || stopping {
		return ErrAppNotRunning
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(life, cancel)
	defer stop()
	if life.Err() != nil {
		return ErrAppNotRunning
	}
	if err := a.lock(ctx); err != nil {
		return err
	}
	defer a.unlock()
	if a.State() != StateRunning || life.Err() != nil {
		return ErrAppNotRunning
	}
	old := a.Config()
	next, err := a.loader.Load(ctx, a.load)
	if err != nil {
		if detail, ok := errors.AsType[*missingAdapter](err); ok {
			if detail.name == "httpclient" {
				return errors.Join(ErrRestartRequired, detail)
			}
			return detail
		}
		if detail, ok := errors.AsType[*config.Error](err); ok && isHTTPConfigError(a.load, detail) {
			return errors.Join(ErrRestartRequired, err)
		}
		return err
	}
	before, _ := old.Value("httpclient")
	after, _ := next.Value("httpclient")
	if old.NamedSourcesChanged(next) || !equalConfigValue(before, after) {
		return fmt.Errorf("%w: httpclient", ErrRestartRequired)
	}
	files := make(map[string]bool)
	for _, file := range next.Files() {
		files[file] = true
	}
	for _, file := range old.Files() {
		if !files[file] {
			return &config.Error{Kind: config.ErrSource, Source: file}
		}
	}
	changed := make(map[string]bool)
	for _, section := range a.sections {
		x, _ := old.Value(section)
		y, _ := next.Value(section)
		if !equalConfigValue(x, y) {
			changed[section] = true
		}
	}
	if len(changed) == 0 && len(files) == len(old.Files()) && !old.OriginsChanged(next) {
		return nil
	}
	sections := maps.Clone(changed)
	var participants []config.ReloadParticipant
	// A reload is all-or-nothing: the published snapshot must never describe
	// static settings (addresses, DSNs, writers) that the running modules do not
	// use, and cross-section validation only ran against the complete new set.
	// Collect every section that needs a restart so one diagnostic names them all.
	var restart []string
	for _, e := range a.ordered {
		section := e.spec.Section
		if !sections[section] {
			continue
		}
		delete(sections, section)
		if enabled(old, section) != enabled(next, section) {
			restart = append(restart, section+".enabled")
			continue
		}
		participant, ok := e.module.(config.ReloadParticipant)
		if !ok {
			restart = append(restart, section)
			continue
		}
		participants = append(participants, participant)
	}
	for _, section := range a.sections {
		if sections[section] && !a.dynamic[section] {
			restart = append(restart, section)
		}
	}
	if len(restart) != 0 {
		slices.Sort(restart)
		return fmt.Errorf("%w: %s (until restarted or reverted on disk, no change in this configuration set is applied, including dynamic ones)",
			ErrRestartRequired, strings.Join(restart, ", "))
	}
	return a.store.Reload(ctx, next, participants...)
}

func isHTTPConfigError(load config.LoadOptions, detail *config.Error) bool {
	// A wrong top-level section reports the offending key as Path. The
	// configured source file still determines which module owns the error.
	return detail.Path == "httpclient" || strings.HasPrefix(detail.Path, "httpclient.") ||
		detail.Source == filepath.Join(load.BaseDir, "base", "httpclient.toml") ||
		detail.Source == filepath.Join(load.BaseDir, string(load.Environment), "httpclient.toml")
}

// Snapshot values are normalized TOML scalars, maps and slices. A NaN at
// the same position is unchanged across independent loads.
func equalConfigValue(x, y any) bool {
	switch v := x.(type) {
	case float64:
		w, ok := y.(float64)
		return ok && (v == w || math.IsNaN(v) && math.IsNaN(w))
	case map[string]any:
		w, ok := y.(map[string]any)
		return ok && maps.EqualFunc(v, w, equalConfigValue)
	case []any:
		w, ok := y.([]any)
		return ok && slices.EqualFunc(v, w, equalConfigValue)
	default:
		return reflect.DeepEqual(x, y)
	}
}
