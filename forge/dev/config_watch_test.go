//go:build dev

package dev_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/forge/dev"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
	"github.com/RongStudy/forgeGo/toolkit/config"
	"github.com/RongStudy/forgeGo/toolkit/logger"
)

func devRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"base", "development"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	return root
}
func testApp(t *testing.T, root string, extra ...forge.Option) *forge.App {
	t.Helper()
	opts := []forge.Option{forge.WithConfigDir(root), forge.WithEnvironment(config.Development), forge.WithFallbackLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))}
	a, e := forge.New(append(opts, extra...)...)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	return a
}
func start(t *testing.T, a *forge.App) {
	t.Helper()
	if e := a.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
}
func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	for !condition() {
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatal("reload did not become visible")
		}
	}
}

func TestAppWatcherFullReloadAndFailuresKeepOldConfig(t *testing.T) {
	root := devRoot(t)
	appPath := filepath.Join(root, "base", "app.toml")
	loggerPath := filepath.Join(root, "development", "logger.toml")
	write(t, appPath, "[app]\nconfig_watch=true\n")
	write(t, loggerPath, "[logger]\nmin_level='info'\n")
	a := testApp(t, root, forge.WithModules(logmodule.New(logger.WithOutput(io.Discard, io.Discard))))
	calls := make(chan error, 12)
	if e := dev.Enable(a, dev.WatchOptions{Files: []string{loggerPath, appPath}, Debounce: 40 * time.Millisecond, OnError: func(e error) { calls <- e }}); e != nil {
		t.Fatal(e)
	}
	start(t, a)
	l, e := logmodule.Get(a)
	if e != nil {
		t.Fatal(e)
	}
	initial := a.Config().Version()
	replacement(t, loggerPath, "[logger]\nmin_level='trace'\n")
	waitFor(t, func() bool { return a.Config().Version() > initial && l.MinLevel() == logger.TraceLevel })
	good := a.Config().Version()
	for _, tc := range []struct {
		body string
		err  error
	}{{"[logger]\nmin_level=\"hidden-bad\n", config.ErrSource}, {"[logger]\nmin_level='debug'\nformat='console'\n", forge.ErrRestartRequired}} {
		replacement(t, loggerPath, tc.body)
		select {
		case err := <-calls:
			if !errors.Is(err, tc.err) || strings.Contains(err.Error(), "hidden-bad") {
				t.Fatal(err)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("reload rejection not recorded")
		}
		if a.Config().Version() != good || l.MinLevel() != logger.TraceLevel {
			t.Fatal("failure changed live config")
		}
	}
	if err := os.Remove(loggerPath); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-calls:
		if !errors.Is(e, config.ErrSource) {
			t.Fatal(e)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("remove not observed")
	}
	if a.Config().Version() != good {
		t.Fatal("missing file replaced active config")
	}
	replacement(t, loggerPath, "[logger]\nmin_level='debug'\n")
	waitFor(t, func() bool { return l.MinLevel() == logger.DebugLevel })
	if e := a.Shutdown(context.Background()); e != nil {
		t.Fatal(e)
	}
	replacement(t, loggerPath, "[logger]\nmin_level='info'\n")
	if e := a.ReloadConfig(context.Background()); !errors.Is(e, forge.ErrAppNotRunning) {
		t.Fatal(e)
	}
}

type business struct {
	Value string `toml:"value"`
}
type reloader struct {
	name    string
	events  *[]string
	failure error
}
type moduleConfig struct {
	Enabled bool   `toml:"enabled"`
	Value   string `toml:"value"`
}

func (m reloader) Name() string                         { return m.name }
func (reloader) DependsOn() []string                    { return nil }
func (reloader) Init(context.Context, *forge.App) error { return nil }
func (reloader) Start(context.Context) error            { return nil }
func (reloader) Stop(context.Context) error             { return nil }
func (m reloader) ConfigSpec() forge.ConfigSpec {
	return forge.ConfigSpec{Section: m.name, Schema: moduleConfig{}, Defaults: moduleConfig{true, "old"}}
}
func (m reloader) PrepareReload(context.Context, *config.Snapshot, *config.Snapshot) (config.PreparedChange, error) {
	*m.events = append(*m.events, "prepare:"+m.name)
	if m.failure != nil {
		return nil, m.failure
	}
	return change{m}, nil
}

type change struct{ m reloader }

func (c change) Commit()   { *c.m.events = append(*c.m.events, "commit:"+c.m.name) }
func (c change) Rollback() { *c.m.events = append(*c.m.events, "rollback:"+c.m.name) }

func TestReloadRollbackStaticAndDynamicPolicy(t *testing.T) {
	root := devRoot(t)
	feature := filepath.Join(root, "development", "feature.toml")
	write(t, feature, "[feature]\nvalue='old'\n")
	var events []string
	fail := errors.New("hidden-prepare-data")
	a := testApp(t, root, forge.WithSchemas(map[string]any{"feature": business{}}), forge.WithDynamicSections("feature"), forge.WithModules(reloader{"one", &events, nil}, reloader{"two", &events, fail}))
	start(t, a)
	old := a.Config().Version()
	replacement(t, feature, "[feature]\nvalue='new'\n")
	for _, name := range []string{"one", "two"} {
		write(t, filepath.Join(root, "development", name+".toml"), "["+name+"]\nvalue='new'\n")
	}
	e := a.ReloadConfig(context.Background())
	if !errors.Is(e, fail) || strings.Contains(e.Error(), "hidden-") || a.Config().Version() != old || !reflect.DeepEqual(events, []string{"prepare:one", "prepare:two", "rollback:one"}) {
		t.Fatal(e, events)
	}
	if e := os.Remove(filepath.Join(root, "development", "two.toml")); e != nil {
		t.Fatal(e)
	}
	events = nil
	if e := a.ReloadConfig(context.Background()); e != nil {
		t.Fatal(e)
	}
	if a.Config().Version() <= old || !reflect.DeepEqual(events, []string{"prepare:one", "commit:one"}) {
		t.Fatal(events)
	}
	if v, _ := a.Config().Value("feature.value"); v != "new" {
		t.Fatal(v)
	}
	published := a.Config().Version()
	write(t, filepath.Join(root, "development", "one.toml"), "[one]\nenabled=false\n")
	if e := a.ReloadConfig(context.Background()); !errors.Is(e, forge.ErrRestartRequired) || a.Config().Version() != published {
		t.Fatal(e)
	}
}

// A restart-required edit blocks the whole reload (the published snapshot must
// not claim static values the running modules do not use). The error must name
// every offending section and say so, and reverting the static edit on disk must
// let the pending dynamic edit apply.
func TestReloadRestartRequiredNamesSectionsAndRecoversOnRevert(t *testing.T) {
	root := devRoot(t)
	dir := filepath.Join(root, "development")
	static := filepath.Join(dir, "static.toml")
	flags := filepath.Join(dir, "feature.toml")
	write(t, static, "[static]\nvalue='old'\n")
	write(t, flags, "[feature]\nvalue='old'\n")
	a := testApp(t, root, forge.WithSchemas(map[string]any{"static": business{}, "feature": business{}}), forge.WithDynamicSections("feature"))
	start(t, a)
	version := a.Config().Version()
	replacement(t, static, "[static]\nvalue='new'\n")
	replacement(t, flags, "[feature]\nvalue='new'\n")
	err := a.ReloadConfig(t.Context())
	if !errors.Is(err, forge.ErrRestartRequired) || !strings.Contains(err.Error(), "static") || strings.Contains(err.Error(), "feature,") || a.Config().Version() != version {
		t.Fatalf("want restart error naming static only with no publication: %v", err)
	}
	if v, _ := a.Config().Value("feature.value"); v != "old" {
		t.Fatalf("partial publication: %v", v)
	}
	replacement(t, static, "[static]\nvalue='old'\n")
	if err := a.ReloadConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	if v, _ := a.Config().Value("feature.value"); v != "new" || a.Config().Version() <= version {
		t.Fatal("dynamic edit did not apply after the static edit was reverted")
	}
}

func TestReloadTreatsUnchangedNaNAsUnchanged(t *testing.T) {
	root := devRoot(t)
	dir := filepath.Join(root, "development")
	static := filepath.Join(dir, "static.toml")
	flags := filepath.Join(dir, "feature.toml")
	write(t, static, "[static]\nvalues=[nan, 2.0]\n[static.named]\nitem=nan\n")
	write(t, flags, "[feature]\nvalue='old'\n")
	type nonfinite struct {
		Values []float64          `toml:"values"`
		Named  map[string]float64 `toml:"named"`
	}
	a := testApp(t, root, forge.WithSchemas(map[string]any{"static": nonfinite{}, "feature": business{}}), forge.WithDynamicSections("feature"))
	start(t, a)
	version := a.Config().Version()
	if err := a.ReloadConfig(t.Context()); err != nil || a.Config().Version() != version {
		t.Fatal("identical configuration is not a no-op", err)
	}
	replacement(t, flags, "[feature]\nvalue='new'\n")
	if err := a.ReloadConfig(t.Context()); err != nil {
		t.Fatal("unrelated NaN blocked reload", err)
	}
	if v, _ := a.Config().Value("feature.value"); v != "new" || a.Config().Version() <= version {
		t.Fatal(v, a.Config().Version())
	}
	version = a.Config().Version()
	replacement(t, static, "[static]\nvalues=[1.0, 2.0]\n[static.named]\nitem=nan\n")
	if err := a.ReloadConfig(t.Context()); !errors.Is(err, forge.ErrRestartRequired) || a.Config().Version() != version {
		t.Fatal("missed NaN-to-finite static change", err)
	}
}

func TestReloadPublishesOriginOnlyChanges(t *testing.T) {
	root := devRoot(t)
	base := filepath.Join(root, "base", "app.toml")
	overlay := filepath.Join(root, "development", "app.toml")
	write(t, base, "[app]\nname='demo'\n")
	write(t, overlay, "[app]\nversion='dev'\n")
	a := testApp(t, root)
	start(t, a)
	old := a.Config()
	if got := old.Source("app.name"); got != base {
		t.Fatalf("initial source %q, want %q", got, base)
	}
	for _, edit := range []struct{ content, source string }{
		{"[app]\nversion='dev'\nname='demo'\n", overlay},
		{"[app]\nversion='dev'\n", base},
	} {
		version := a.Config().Version()
		replacement(t, overlay, edit.content)
		if err := a.ReloadConfig(t.Context()); err != nil {
			t.Fatal(err)
		}
		current := a.Config()
		if current.Source("app.name") != edit.source || current.Version() <= version || a.Settings().Name != "demo" {
			t.Fatalf("origin-only edit not published: source %q, version %d", current.Source("app.name"), current.Version())
		}
		if err := a.ReloadConfig(t.Context()); err != nil || a.Config().Version() != current.Version() {
			t.Fatalf("unchanged origins should be a no-op: %v", err)
		}
	}
}

type reloadLogOutput struct{ entered, unblock, returned chan struct{} }

func (w reloadLogOutput) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "configuration reloaded") {
		close(w.entered)
		<-w.unblock
		close(w.returned)
	}
	return len(p), nil
}

func TestShutdownDeadlineDuringWatcherLog(t *testing.T) {
	root := devRoot(t)
	file := filepath.Join(root, "development", "logger.toml")
	write(t, file, "[logger]\nmin_level='info'\n")
	w := reloadLogOutput{make(chan struct{}), make(chan struct{}), make(chan struct{})}
	unblock := sync.OnceFunc(func() { close(w.unblock) })
	defer unblock()
	a := testApp(t, root, forge.WithModules(logmodule.New(logger.WithOutput(w, nil))), forge.WithOverrides(map[string]any{"app": map[string]any{"shutdown_timeout": "100ms"}}))
	if err := dev.Enable(a, dev.WatchOptions{Files: []string{file}, Debounce: 25 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	start(t, a)
	replacement(t, file, "[logger]\nmin_level='debug'\n")
	await(t, w.entered)
	stopped := make(chan error, 1)
	go func() { stopped <- a.Shutdown(context.Background()) }()
	select {
	case err := <-stopped:
		if !errors.Is(err, context.DeadlineExceeded) || a.State() != forge.StateStopped {
			t.Fatal(err, a.State())
		}
	case <-time.After(time.Second):
		t.Fatal("watcher log blocked shutdown beyond its budget")
	}
	unblock()
	await(t, w.returned)
}

type blockingReloader struct {
	reloader
	preparing, stopped chan struct{}
	lifetime           context.Context
}

func (m *blockingReloader) PrepareReload(ctx context.Context, _, _ *config.Snapshot) (config.PreparedChange, error) {
	close(m.preparing)
	<-ctx.Done()
	return nil, ctx.Err()
}

func (m *blockingReloader) Start(ctx context.Context) error { m.lifetime = ctx; return nil }
func (m *blockingReloader) Stop(context.Context) error {
	close(m.stopped)
	return m.lifetime.Err() // Reload cancellation must not cancel ordinary requests before drain.
}

func TestShutdownCancelsInFlightReloadBeforeTakingLifecycleLock(t *testing.T) {
	for _, name := range []string{"watcher", "manual"} {
		t.Run(name, func(t *testing.T) {
			root := devRoot(t)
			file := filepath.Join(root, "development", "one.toml")
			write(t, file, "[one]\nvalue='old'\n")
			m := &blockingReloader{reloader: reloader{name: "one"}, preparing: make(chan struct{}), stopped: make(chan struct{})}
			a := testApp(t, root, forge.WithModules(m), forge.WithOverrides(map[string]any{"app": map[string]any{"shutdown_timeout": "1s"}}))
			if name == "watcher" {
				if err := dev.Enable(a, dev.WatchOptions{Files: []string{file}, Debounce: 25 * time.Millisecond}); err != nil {
					t.Fatal(err)
				}
			}
			life, cancel := context.WithCancel(t.Context())
			defer cancel()
			if err := a.Start(life); err != nil {
				t.Fatal(err)
			}
			replacement(t, file, "[one]\nvalue='new'\n")
			manual := make(chan error, 1)
			if name == "manual" {
				go func() { manual <- a.ReloadConfig(life) }()
			}
			await(t, m.preparing)
			initial := a.Config().Version()
			if err := a.Shutdown(t.Context()); err != nil || a.State() != forge.StateStopped {
				t.Fatal(err, a.State())
			}
			await(t, m.stopped)
			await(t, a.Done())
			if a.Config().Version() != initial {
				t.Fatal("cancelled reload committed")
			}
			if name == "manual" {
				if err := <-manual; !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestShutdownContinuesAfterCallerTimesOutWaitingForReload(t *testing.T) {
	root := devRoot(t)
	preparing, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var unblock = sync.OnceFunc(func() { close(release) })
	defer unblock()
	loads := 0
	m := &blockingReloader{reloader: reloader{name: "one"}, stopped: make(chan struct{})}
	a := testApp(t, root, forge.WithModules(m), forge.WithValidators(func(ctx context.Context, _ *config.Snapshot) error {
		loads++
		if loads == 1 {
			return nil
		}
		close(preparing)
		<-ctx.Done()
		close(canceled)
		<-release
		return ctx.Err()
	}))
	start(t, a)
	reloaded := make(chan error, 1)
	go func() { reloaded <- a.ReloadConfig(t.Context()) }()
	await(t, preparing)
	caller, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := a.Shutdown(caller); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("caller should time out while reload holds the lock: %v", err)
	}
	await(t, canceled)
	if a.Readiness(t.Context()).Ready {
		t.Fatal("accepted shutdown still reported ready")
	}
	unblock()
	await(t, a.Done()) // No second Shutdown call should be needed to start cleanup.
	await(t, m.stopped)
	if err := <-reloaded; !errors.Is(err, context.Canceled) {
		t.Fatalf("reload was not canceled: %v", err)
	}
	if err := a.Shutdown(t.Context()); err != nil || a.State() != forge.StateStopped {
		t.Fatalf("unexpected completed shutdown result: %v, %v", err, a.State())
	}
}
func TestWatchRejectsProductionAndRequiresAttachment(t *testing.T) {
	root := devRoot(t)
	a, e := forge.New(forge.WithConfigDir(root), forge.WithEnvironment(config.Production))
	if e != nil {
		t.Fatal(e)
	}
	if e := dev.Enable(a, dev.WatchOptions{Dirs: []string{root}}); !errors.Is(e, dev.ErrDevelopmentFeatureUnavailable) {
		t.Fatal(e)
	}
	write(t, filepath.Join(root, "development", "app.toml"), "[app]\nconfig_watch=true\n")
	a = testApp(t, root)
	if e := a.Start(context.Background()); !errors.Is(e, dev.ErrDevelopmentFeatureUnavailable) || a.State() != forge.StateFailed {
		t.Fatal(e)
	}
}
