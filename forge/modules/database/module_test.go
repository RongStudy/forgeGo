package database_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/RongStudy/forgeGo/forge"
	module "github.com/RongStudy/forgeGo/forge/modules/database"
	"github.com/RongStudy/forgeGo/toolkit/config"
	"github.com/RongStudy/forgeGo/toolkit/database"
	"github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
)

func newApp(t *testing.T, enabled bool, mods ...forge.Module) *forge.App {
	t.Helper()
	a, err := forge.New(forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Test), forge.WithModules(mods...),
		forge.WithOverrides(map[string]any{"database": map[string]any{"enabled": enabled, "connect_timeout": "30s"}}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := a.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return a
}

func TestSQLOnlyModule(t *testing.T) {
	t.Setenv("FORGE_DATABASE_DSN", ":memory:")
	t.Setenv("FORGE_DATABASE_MAX_OPEN_CONNS", "1")
	var opened *sql.DB
	m := module.New(func(_ context.Context, cfg database.Config) (*sql.DB, error) {
		if cfg.DSN != ":memory:" || cfg.MaxOpenConns != 12 {
			t.Fatal("opener did not receive env override and config defaults")
		}
		var err error
		opened, err = driver.Open(cfg.DSN)
		return opened, err
	})
	// Overrides win over env and provide a valid idle/open configuration.
	a, err := forge.New(forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Test), forge.WithModules(m),
		forge.WithOverrides(map[string]any{"database": map[string]any{"enabled": true, "max_open_conns": 12, "connect_timeout": "30s"}}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	if opened != nil {
		t.Fatal("New opened a pool")
	}
	if _, err := module.Get(a); !errors.Is(err, forge.ErrResourceUnavailable) {
		t.Fatal(err)
	}
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	pool, err := module.Get(a)
	if err != nil || pool != opened {
		t.Fatal("unexpected SQL handle", err)
	}
	var n int
	if err := pool.QueryRowContext(t.Context(), "SELECT 42").Scan(&n); err != nil || n != 42 {
		t.Fatal("native SQLite query failed", err)
	}
	if health := a.Readiness(t.Context()); !health.Ready || len(health.Components) != 1 || !health.Components[0].Required {
		t.Fatalf("unexpected readiness: %+v", health)
	}
	if err := a.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := pool.PingContext(t.Context()); err == nil {
		t.Fatal("App did not close its SQL pool")
	}
}

func TestDisabledSQLModuleNeverOpensPool(t *testing.T) {
	a := newApp(t, false, module.New(func(context.Context, database.Config) (*sql.DB, error) {
		t.Fatal("disabled module called opener")
		return nil, nil
	}))
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := module.Get(a); !errors.Is(err, forge.ErrModuleDisabled) {
		t.Fatal(err)
	}
	if health := a.Readiness(t.Context()); !health.Ready || len(health.Components) != 0 {
		t.Fatalf("disabled module should not affect readiness: %+v", health)
	}
}

type failingModule struct{ err error }

func (m failingModule) Name() string                           { return "failing" }
func (m failingModule) DependsOn() []string                    { return []string{"database"} }
func (m failingModule) Init(context.Context, *forge.App) error { return m.err }
func (m failingModule) Start(context.Context) error            { return nil }
func (m failingModule) Stop(context.Context) error             { return nil }

func TestSQLModuleRollbackClosesPool(t *testing.T) {
	var opened *sql.DB
	cause := errors.New("dependent module failed")
	a := newApp(t, true, module.New(func(context.Context, database.Config) (*sql.DB, error) {
		var err error
		opened, err = driver.Open(":memory:")
		return opened, err
	}), failingModule{err: cause})
	if err := a.Start(t.Context()); !errors.Is(err, cause) {
		t.Fatal("expected dependent failure", err)
	}
	if opened == nil || opened.PingContext(t.Context()) == nil {
		t.Fatal("rollback did not close the database pool")
	}
}
