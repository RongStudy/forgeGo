package redis_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	redis "github.com/RongStudy/forgeGo/forge/modules/redis"
	"github.com/alicebob/miniredis/v2"
	native "github.com/redis/go-redis/v9"
)

func TestNamedConnections(t *testing.T) {
	cache := miniredis.RunT(t)
	jobs := miniredis.RunT(t)
	disabled := miniredis.RunT(t)
	cache.RequireAuth("test-cache-password")
	t.Setenv("FORGE_REDIS_CACHE_PASSWORD", "test-cache-password")
	t.Setenv("FORGE_REDIS_JOBS_ADDR", jobs.Addr())
	root := t.TempDir()
	writeConfig(t, root, "redis_cache", fmt.Sprintf("enabled = true\naddr = %q\n", cache.Addr()))
	writeConfig(t, root, "redis_jobs", "enabled = true\nhealth_required = false\n")
	writeConfig(t, root, "redis_disabled", fmt.Sprintf("addr = %q\nmin_idle_conns = 2\n", disabled.Addr()))
	app, err := forge.New(forge.WithConfigDir(root), forge.WithEnvironment("test"),
		forge.WithModules(redis.NewNamed("cache"), redis.NewNamed("jobs"), redis.NewNamed("disabled")))
	if err != nil {
		t.Fatal(err)
	}
	if cache.TotalConnectionCount()+jobs.TotalConnectionCount()+disabled.TotalConnectionCount() != 0 {
		t.Fatal("constructing the app dialed Redis")
	}
	ctx := t.Context()
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Shutdown(context.WithoutCancel(ctx)) })
	cacheClient, err := redis.GetNamed(app, "cache")
	if err != nil {
		t.Fatal(err)
	}
	jobClient, err := redis.GetNamed(app, "jobs")
	if err != nil {
		t.Fatal(err)
	}
	if err := cacheClient.Set(ctx, "shared-key", "cache", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := jobClient.Set(ctx, "shared-key", "jobs", 0).Err(); err != nil {
		t.Fatal(err)
	}
	cacheValue, _ := cache.Get("shared-key")
	jobValue, _ := jobs.Get("shared-key")
	if cacheValue != "cache" || jobValue != "jobs" {
		t.Fatalf("instances crossed: %q, %q", cacheValue, jobValue)
	}
	if _, err := redis.Get(app); !errors.Is(err, forge.ErrModuleNotRegistered) {
		t.Fatalf("default lookup: %v", err)
	}
	if _, err := redis.GetNamed(app, "disabled"); !errors.Is(err, forge.ErrModuleDisabled) || disabled.TotalConnectionCount() != 0 {
		t.Fatalf("disabled lookup = %v, dials = %d", err, disabled.TotalConnectionCount())
	}
	jobs.SetError("offline")
	health := app.Readiness(ctx)
	if !health.Ready || len(health.Components) != 2 || health.Components[1].Name != "redis_jobs" || health.Components[1].Ready {
		t.Fatalf("optional failure: %+v", health)
	}
	cache.SetError("offline")
	if health := app.Readiness(ctx); health.Ready || len(health.Components) != 2 || health.Components[0].Ready {
		t.Fatalf("required failure: %+v", health)
	}
	if err := app.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if cacheClient.PoolStats().TotalConns != 0 || jobClient.PoolStats().TotalConns != 0 {
		t.Fatal("app did not close both pools")
	}
	if _, err := redis.GetNamed(app, "cache"); !errors.Is(err, forge.ErrResourceUnavailable) {
		t.Fatalf("lookup after shutdown: %v", err)
	}
}

func TestNamedConnectionStartupRollback(t *testing.T) {
	first := miniredis.RunT(t)
	second := miniredis.RunT(t)
	second.SetError("startup ping failed")
	root := t.TempDir()
	writeConfig(t, root, "redis", fmt.Sprintf("enabled = true\naddr = %q\n", first.Addr()))
	writeConfig(t, root, "redis_secondary", fmt.Sprintf("enabled = true\naddr = %q\n", second.Addr()))
	app, err := forge.New(forge.WithConfigDir(root), forge.WithEnvironment("test"), forge.WithModules(redis.New(), redis.NewNamed("secondary")))
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "init redis_secondary") {
		t.Fatalf("unexpected startup result: %v", err)
	}
	if first.TotalConnectionCount() == 0 || second.TotalConnectionCount() == 0 {
		t.Fatal("startup did not reach both instances")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for first.CurrentConnectionCount()+second.CurrentConnectionCount() != 0 {
		select {
		case <-ctx.Done():
			t.Fatal("startup rollback left Redis connections open")
		case <-ticker.C:
		}
	}
}

func TestNamedConnectionRegistrationErrors(t *testing.T) {
	root := t.TempDir()
	writeConfig(t, root, "redis_cache", "enabled = true\n")
	for _, tc := range []struct {
		name    string
		modules []forge.Module
		want    error
	}{
		{"unregistered", []forge.Module{redis.New()}, forge.ErrModuleNotRegistered},
		{"duplicate", []forge.Module{redis.NewNamed("cache"), redis.NewNamed("cache")}, forge.ErrModuleDuplicate},
		{"empty", []forge.Module{redis.NewNamed("")}, forge.ErrModuleInvalid},
		{"invalid name", []forge.Module{redis.NewNamed("Cache")}, forge.ErrModuleInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := forge.Preflight(t.Context(), nil, forge.WithConfigDir(root), forge.WithEnvironment("test"), forge.WithModules(tc.modules...))
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestShutdownContinuesAfterRedisWaitBudget(t *testing.T) {
	server := miniredis.RunT(t)
	root := t.TempDir()
	writeConfig(t, root, "app", "shutdown_timeout = '100ms'\n")
	writeConfig(t, root, "redis", fmt.Sprintf("enabled = true\naddr = %q\n", server.Addr()))
	tail := &shutdownObserver{stopped: make(chan struct{})}
	app, err := forge.New(forge.WithConfigDir(root), forge.WithEnvironment("test"), forge.WithModules(tail, redis.New()))
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Shutdown(context.WithoutCancel(t.Context())) })
	client, err := redis.Get(app)
	if err != nil {
		t.Fatal(err)
	}
	hook := waitingPipelineHook{started: make(chan struct{}), release: make(chan struct{})}
	finish := sync.OnceFunc(func() { close(hook.release) })
	defer finish()
	client.AddHook(hook)
	pipeline, err := client.AsyncAutoPipeline()
	if err != nil {
		t.Fatal(err)
	}
	command := pipeline.Do(t.Context(), "ping")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case <-hook.started:
	case <-ctx.Done():
		t.Fatal("pipeline did not enter the hook")
	}
	if err := app.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "stop redis") {
		t.Fatalf("shutdown error = %v, want the Redis stop deadline", err)
	}
	select {
	case <-tail.stopped:
	default:
		t.Fatal("Redis prevented the next module from stopping")
	}
	finish()
	_ = command.Err() // Join the dispatch before returning.
}

type shutdownObserver struct{ stopped chan struct{} }

func (*shutdownObserver) Name() string                           { return "shutdown_observer" }
func (*shutdownObserver) DependsOn() []string                    { return nil }
func (*shutdownObserver) Init(context.Context, *forge.App) error { return nil }
func (*shutdownObserver) Start(context.Context) error            { return nil }
func (m *shutdownObserver) Stop(context.Context) error {
	close(m.stopped)
	return nil
}

type waitingPipelineHook struct{ started, release chan struct{} }

func (waitingPipelineHook) DialHook(next native.DialHook) native.DialHook { return next }
func (h waitingPipelineHook) ProcessHook(next native.ProcessHook) native.ProcessHook {
	return func(ctx context.Context, cmd native.Cmder) error {
		close(h.started)
		<-h.release
		return next(ctx, cmd)
	}
}
func (waitingPipelineHook) ProcessPipelineHook(next native.ProcessPipelineHook) native.ProcessPipelineHook {
	return next
}

func writeConfig(t *testing.T, root, section, fields string) {
	t.Helper()
	dir := filepath.Join(root, "base")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, section+".toml"), []byte("["+section+"]\n"+fields), 0600); err != nil {
		t.Fatal(err)
	}
}
