package gorm_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/RongStudy/forgeGo/forge"
	sqlmodule "github.com/RongStudy/forgeGo/forge/modules/database"
	module "github.com/RongStudy/forgeGo/forge/modules/gorm"
	"github.com/RongStudy/forgeGo/toolkit/config"
	"github.com/RongStudy/forgeGo/toolkit/database"
	"github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"
)

type brokenDialect struct {
	gorm.Dialector
	err error
}

func (d brokenDialect) Initialize(*gorm.DB) error { return d.err }

func TestFailedGORMBindingClosesPool(t *testing.T) {
	cause := errors.New("secret-driver-detail")
	for _, tc := range []struct {
		name    string
		factory module.DialectorFunc
		want    error
	}{
		{"missing factory", nil, module.ErrMissingDialector},
		{"nil dialect", func(context.Context, *sql.DB) gorm.Dialector { return nil }, module.ErrMissingDialector},
		{"initialize failure", func(context.Context, *sql.DB) gorm.Dialector { return brokenDialect{err: cause} }, cause},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pool *sql.DB
			a := newApp(t, module.New(func(context.Context, database.Config) (*sql.DB, error) {
				var err error
				pool, err = driver.Open(":memory:")
				return pool, err
			}, tc.factory))
			err := a.Start(t.Context())
			if !errors.Is(err, tc.want) || strings.Contains(fmt.Sprintf("%v / %+v / %#v", err, err, err), "secret-driver-detail") {
				t.Fatal("expected sanitized error preserving original cause", err)
			}
			if pool == nil || pool.PingContext(t.Context()) == nil || a.State() != forge.StateFailed {
				t.Fatal("bind failure left a usable pool or wrong App state")
			}
		})
	}
}

func TestGORMRejectsDifferentPool(t *testing.T) {
	pool, err := driver.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
	}()
	other, err := driver.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := other.Close(); err != nil {
			t.Error(err)
		}
	}()
	a := newApp(t, module.New(func(context.Context, database.Config) (*sql.DB, error) { return pool, nil },
		func(context.Context, *sql.DB) gorm.Dialector { return gormlite.OpenDB(other) }))
	if err := a.Start(t.Context()); !errors.Is(err, module.ErrPoolMismatch) {
		t.Fatal(err)
	}
	if pool.PingContext(t.Context()) == nil || other.PingContext(t.Context()) == nil {
		t.Fatal("mismatched pool initialization left a pool open")
	}
}

func TestGORMGetOnSQLOnlyModule(t *testing.T) {
	a := newApp(t, sqlmodule.New(func(context.Context, database.Config) (*sql.DB, error) { return driver.Open(":memory:") }))
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := module.Get(a); !errors.Is(err, forge.ErrResourceUnavailable) {
		t.Fatal(err)
	}
	if _, err := module.SQLDB(a); err != nil {
		t.Fatal(err)
	}
}

func newApp(t *testing.T, mod forge.Module) *forge.App {
	t.Helper()
	a, err := forge.New(forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Test), forge.WithModules(mod),
		forge.WithOverrides(map[string]any{"database": map[string]any{"enabled": true, "connect_timeout": "30s"}}))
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
