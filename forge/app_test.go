package forge_test

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/RongStudy/forgeGo/toolkit/config"
)

type testModule struct {
	name           string
	deps, optional []string
	init           func(context.Context, *forge.App) error
	start, stop    func(context.Context) error
}

func (m *testModule) Name() string                { return m.name }
func (m *testModule) DependsOn() []string         { return m.deps }
func (m *testModule) OptionalDependsOn() []string { return m.optional }
func (m *testModule) Init(ctx context.Context, a *forge.App) error {
	if m.init != nil {
		return m.init(ctx, a)
	}
	return nil
}
func (m *testModule) Start(ctx context.Context) error {
	if m.start != nil {
		return m.start(ctx)
	}
	return nil
}
func (m *testModule) Stop(ctx context.Context) error {
	if m.stop != nil {
		return m.stop(ctx)
	}
	return nil
}

type moduleConfig struct {
	Enabled bool `toml:"enabled"`
}
type configured struct {
	*testModule
	enabled bool
}

func (m configured) ConfigSpec() forge.ConfigSpec {
	return forge.ConfigSpec{Section: m.name, Schema: moduleConfig{}, Defaults: moduleConfig{m.enabled}}
}

type healthModule struct {
	*testModule
	required bool
	check    func(context.Context) error
}

func (m healthModule) HealthRequired() bool            { return m.required }
func (m healthModule) Check(ctx context.Context) error { return m.check(ctx) }

func options(t *testing.T, more ...forge.Option) []forge.Option {
	t.Helper()
	return append([]forge.Option{forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Test), forge.WithFallbackLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))}, more...)
}
func app(t *testing.T, opts ...forge.Option) *forge.App {
	t.Helper()
	a, e := forge.New(options(t, opts...)...)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	return a
}
func record(name string, events *[]string) *testModule {
	return &testModule{name: name, init: func(context.Context, *forge.App) error { *events = append(*events, "init:"+name); return nil }, start: func(context.Context) error { *events = append(*events, "start:"+name); return nil }, stop: func(context.Context) error { *events = append(*events, "stop:"+name); return nil }}
}
func verify(t *testing.T, events []string, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events=%v want %v", events, want)
	}
}

func TestModuleLifecycleContextsBindOwningApp(t *testing.T) {
	other := app(t)
	var got []*forge.App
	recordApp := func(ctx context.Context) error {
		got = append(got, forge.FromContext(ctx).App())
		return nil
	}
	m := &testModule{
		name:  "worker",
		init:  func(ctx context.Context, _ *forge.App) error { return recordApp(ctx) },
		start: recordApp,
		stop:  recordApp,
	}
	a := app(t, forge.WithModules(m))
	ctx := other.Context(t.Context())
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []*forge.App{a, a, a}) {
		t.Fatal("Init, Start, and Stop must all use the owning App")
	}
	unbound := forge.FromContext(t.Context())
	if unbound.App() != nil {
		t.Fatal("unbound context inherited an App")
	}
	unbound.Info("safe to call without an App")
}

func TestStableDependencyLayersAndReverseStop(t *testing.T) {
	var events []string
	child := record("child", &events)
	child.deps = []string{"base"}
	independent := record("independent", &events)
	base := record("base", &events)
	last := record("last", &events)
	last.optional = []string{"base", "not_present"}
	disabled := configured{record("disabled", &events), false}
	a := app(t, forge.WithModules(child, independent, base, last, disabled))
	if a.State() != forge.StateNew || len(events) != 0 {
		t.Fatal("New allocated resources")
	}
	if e := a.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	if !a.Live() || !a.Readiness(context.Background()).Ready {
		t.Fatal("not ready")
	}
	if _, e := a.Resource("disabled"); !errors.Is(e, forge.ErrModuleDisabled) {
		t.Fatal(e)
	}
	if _, e := a.Resource("missing"); !errors.Is(e, forge.ErrModuleNotRegistered) {
		t.Fatal(e)
	}
	if e := a.Start(context.Background()); !errors.Is(e, forge.ErrAppAlreadyRunning) {
		t.Fatal(e)
	}
	if e := a.Shutdown(context.Background()); e != nil {
		t.Fatal(e)
	}
	if e := a.Shutdown(context.Background()); e != nil {
		t.Fatal(e)
	}
	if a.State() != forge.StateStopped || a.Live() {
		t.Fatal("wrong terminal state")
	}
	select {
	case <-a.Done():
	default:
		t.Fatal("done not closed")
	}
	verify(t, events, "init:independent", "init:base", "init:child", "init:last", "start:independent", "start:base", "start:child", "start:last", "stop:last", "stop:child", "stop:base", "stop:independent")
}

// A listener started by an early module can be probed while later modules are
// still starting. Liveness must already be true; readiness must still be false.
func TestLiveDuringSlowStartupButNotReady(t *testing.T) {
	var a *forge.App
	var duringInit, duringStart, readyDuringStart bool
	first := &testModule{name: "first", init: func(context.Context, *forge.App) error { duringInit = a.Live(); return nil },
		start: func(ctx context.Context) error {
			duringStart = a.Live()
			readyDuringStart = a.Readiness(ctx).Ready
			return nil
		}}
	a = app(t, forge.WithModules(first))
	if a.Live() {
		t.Fatal("live before start")
	}
	if e := a.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	if !duringInit || !duringStart || readyDuringStart {
		t.Fatalf("live during init=%v start=%v, ready during start=%v", duringInit, duringStart, readyDuringStart)
	}
	if e := a.Shutdown(context.Background()); e != nil || a.Live() {
		t.Fatalf("live after shutdown: %v", e)
	}
}

func TestInvalidRegistryAndDependencyGraph(t *testing.T) {
	base := &testModule{name: "base"}
	table := []struct {
		modules []forge.Module
		is      error
		text    string
	}{{[]forge.Module{nil}, forge.ErrModuleInvalid, ""}, {[]forge.Module{(*testModule)(nil)}, forge.ErrModuleInvalid, ""}, {[]forge.Module{&testModule{name: "bad name"}}, forge.ErrModuleInvalid, ""}, {[]forge.Module{base, base}, forge.ErrModuleDuplicate, "base"}, {[]forge.Module{&testModule{name: "child", deps: []string{"base"}}}, forge.ErrModuleDependencyMissing, "child needs base"}, {[]forge.Module{&testModule{name: "child", deps: []string{"base"}}, configured{base, false}}, forge.ErrModuleDisabled, "base"}, {[]forge.Module{&testModule{name: "one", deps: []string{"two"}}, &testModule{name: "two", deps: []string{"one"}}}, forge.ErrModuleCycle, "one -> two -> one"}}
	for _, tc := range table {
		_, e := forge.New(options(t, forge.WithModules(tc.modules...))...)
		if !errors.Is(e, tc.is) || !strings.Contains(e.Error(), tc.text) {
			t.Fatalf("want %v %q: %v", tc.is, tc.text, e)
		}
	}
}
func TestEnabledUnavailableAndConfiguredDisabled(t *testing.T) {
	for _, configuredValues := range []map[string]any{{"enabled": true}, {"enabled": true, "addr": "localhost:6379"}} {
		_, e := forge.New(options(t, forge.WithOverrides(map[string]any{"redis": configuredValues}))...)
		if !errors.Is(e, forge.ErrModuleNotRegistered) || !strings.Contains(e.Error(), "redis") {
			t.Fatal(e)
		}
	}
	m := configured{&testModule{name: "redis", init: func(context.Context, *forge.App) error { return errors.New("disabled Init called") }}, true}
	if _, err := forge.New(options(t, forge.WithModules(m), forge.WithOverrides(map[string]any{"redis": map[string]any{"Enabled": false}}))...); !errors.Is(err, config.ErrUnknownField) {
		t.Fatal("non-canonical enabled key should not be accepted", err)
	}
	a := app(t, forge.WithModules(m), forge.WithOverrides(map[string]any{"redis": map[string]any{"enabled": false}}))
	if e := a.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
}
func TestRollbackOnPartialInitAndStart(t *testing.T) {
	for _, phase := range []string{"init", "start"} {
		t.Run(phase, func(t *testing.T) {
			var events []string
			one, two, three := record("one", &events), record("two", &events), record("three", &events)
			fault, cleanup := errors.New("injected failure"), errors.New("cleanup failure")
			two.stop = func(ctx context.Context) error {
				if ctx.Err() != nil {
					t.Error("rollback inherited cancellation")
				}
				events = append(events, "stop:two")
				return cleanup
			}
			if phase == "init" {
				two.init = func(context.Context, *forge.App) error { events = append(events, "init:two"); return fault }
			} else {
				two.start = func(context.Context) error { events = append(events, "start:two"); return fault }
			}
			a := app(t, forge.WithModules(one, two, three))
			e := a.Start(context.Background())
			if !errors.Is(e, fault) || !errors.Is(e, cleanup) || a.State() != forge.StateFailed {
				t.Fatal(e, a.State())
			}
			if phase == "init" {
				verify(t, events, "init:one", "init:two", "stop:two", "stop:one")
			} else {
				verify(t, events, "init:one", "init:two", "init:three", "start:one", "start:two", "stop:three", "stop:two", "stop:one")
			}
			if e := a.Shutdown(context.Background()); !errors.Is(e, cleanup) {
				t.Fatal(e)
			}
		})
	}
}
func TestShutdownDeadlineAndErrorAggregation(t *testing.T) {
	var events []string
	early, late := record("early", &events), record("late", &events)
	first, second := errors.New("early failure"), errors.New("late failure")
	early.stop = func(ctx context.Context) error {
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Error("expected expired context")
		}
		events = append(events, "stop:early")
		return first
	}
	late.stop = func(ctx context.Context) error { <-ctx.Done(); events = append(events, "stop:late"); return second }
	a := app(t, forge.WithModules(early, late), forge.WithOverrides(map[string]any{"app": map[string]any{"shutdown_timeout": "10ms"}}))
	if e := a.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	started := time.Now()
	e := a.Shutdown(context.Background())
	if time.Since(started) > time.Second || !errors.Is(e, context.DeadlineExceeded) || !errors.Is(e, first) || !errors.Is(e, second) {
		t.Fatal(e)
	}
	verify(t, events, "init:early", "init:late", "start:early", "start:late", "stop:late", "stop:early")
}

func TestCanceledShutdownWaitDoesNotCancelCleanup(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	stopFault := errors.New("cleanup returned this result")
	a := app(t, forge.WithModules(&testModule{name: "worker", stop: func(ctx context.Context) error {
		close(entered)
		<-release
		return errors.Join(stopFault, ctx.Err())
	}}))
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	caller, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- a.Shutdown(caller) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("cleanup never began")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("caller did not stop waiting after cancellation")
	}
	unblock()
	if err := a.Shutdown(t.Context()); !errors.Is(err, stopFault) || errors.Is(err, context.Canceled) || a.State() != forge.StateStopped {
		t.Fatalf("unexpected cleanup outcome: %v (%v)", err, a.State())
	}
}
func TestResourcePublicationAndReadiness(t *testing.T) {
	m := healthModule{&testModule{name: "database", init: func(_ context.Context, a *forge.App) error { return a.Provide("database", 42) }}, true, func(context.Context) error { return errors.New("hidden-password") }}
	optional := healthModule{&testModule{name: "optional"}, false, func(context.Context) error { return errors.New("unhealthy") }}
	a := app(t, forge.WithModules(m, optional))
	if _, e := forge.Get[int](a, "database"); !errors.Is(e, forge.ErrResourceUnavailable) {
		t.Fatal(e)
	}
	if e := a.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	if got, e := forge.Get[int](a, "database"); e != nil || got != 42 {
		t.Fatal(got, e)
	}
	if _, e := forge.Get[string](a, "database"); !errors.Is(e, forge.ErrResourceUnavailable) {
		t.Fatal(e)
	}
	health := a.Readiness(context.Background())
	if !a.Live() || health.Ready || len(health.Components) != 2 || strings.Contains(fmt.Sprint(health), "hidden-password") {
		t.Fatal(health)
	}
	_ = a.Shutdown(context.Background())
	if _, e := a.Resource("database"); !errors.Is(e, forge.ErrResourceUnavailable) {
		t.Fatal(e)
	}
}
func TestRunCancellationAndCriticalErrors(t *testing.T) {
	for _, critical := range []bool{false, true} {
		t.Run(fmt.Sprint(critical), func(t *testing.T) {
			started := make(chan struct{})
			failure := errors.New("critical")
			m := &testModule{name: "worker", start: func(context.Context) error { close(started); return nil }}
			a := app(t, forge.WithModules(m))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- a.RunContext(ctx) }()
			<-started
			for a.State() != forge.StateRunning {
				select {
				case e := <-done:
					t.Fatalf("unexpected exit before readiness: %v", e)
				case <-time.After(time.Millisecond):
				}
			}
			if critical {
				a.Fail("worker", failure)
			} else {
				cancel()
			}
			select {
			case e := <-done:
				if critical && !errors.Is(e, failure) || !critical && e != nil {
					t.Fatal(e)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("Run did not exit")
			}
			if a.State() != forge.StateStopped {
				t.Fatal(a.State())
			}
			if e := a.Wait(context.Background()); critical && !errors.Is(e, failure) || !critical && e != nil {
				t.Fatal("unstable terminal result", e)
			}
		})
	}
}

func TestStartupServiceFailureRollsBack(t *testing.T) {
	failure := errors.New("startup worker failed")
	second := errors.New("second worker failure")
	stops := 0
	worker := &testModule{name: "worker", init: func(_ context.Context, a *forge.App) error {
		a.Fail("worker", failure)
		a.Fail("worker", second)
		return nil
	}, stop: func(context.Context) error { stops++; return nil }}
	a := app(t, forge.WithModules(worker))
	if err := a.Start(t.Context()); !errors.Is(err, failure) || errors.Is(err, second) {
		t.Fatal(err)
	}
	if a.State() != forge.StateFailed || stops != 1 || !errors.Is(a.Wait(t.Context()), failure) {
		t.Fatal(a.State(), stops, a.Wait(t.Context()))
	}
}

func TestWaitAfterExternalShutdown(t *testing.T) {
	a := app(t)
	if err := a.Wait(t.Context()); !errors.Is(err, forge.ErrAppNotRunning) {
		t.Fatal(err)
	}
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
}
func TestConcurrentShutdownAndReadiness(t *testing.T) {
	var events []string
	a := app(t, forge.WithModules(record("one", &events)))
	if e := a.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() { _ = a.Live(); _ = a.Readiness(context.Background()); _ = a.Shutdown(context.Background()) })
	}
	wg.Wait()
	verify(t, events, "init:one", "start:one", "stop:one")
}
func TestEnvironmentAndStaticWatchPolicy(t *testing.T) {
	root := t.TempDir()
	if e := os.Mkdir(filepath.Join(root, "production"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, "production", "app.toml"), []byte("[app]\nconfig_watch=true\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := forge.New(forge.WithConfigDir(root), forge.WithEnvironment(config.Production)); !errors.Is(e, forge.ErrDevelopmentFeatureUnavailable) {
		t.Fatal(e)
	}
	t.Setenv("FORGE_CORE_ENV", "test")
	a, e := forge.New(forge.WithConfigDir(root), forge.WithEnvironmentFromEnv("FORGE_CORE_ENV"))
	if e != nil || a.Config().Environment() != config.Test {
		t.Fatal(e)
	}
}
