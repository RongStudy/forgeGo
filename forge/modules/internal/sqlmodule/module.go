// Package sqlmodule shares the SQL pool lifecycle between Forge adapters.
package sqlmodule

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/internal/safeerr"
	"github.com/RongStudy/forgeGo/toolkit/config"
	"github.com/RongStudy/forgeGo/toolkit/database"
)

const name = "database"

type Config struct {
	database.Config
	HealthRequired bool `toml:"health_required"`
}

type resource struct {
	pool   *database.Database
	native any
}

type Module struct {
	name     string
	open     database.OpenFunc
	bind     func(context.Context, *sql.DB) (any, error)
	pool     atomic.Pointer[database.Database]
	required atomic.Bool
}

func New(open database.OpenFunc, bind func(context.Context, *sql.DB) (any, error)) *Module {
	return &Module{name: name, open: open, bind: bind}
}

func NewNamed(connection string, open database.OpenFunc, bind func(context.Context, *sql.DB) (any, error)) *Module {
	return &Module{name: namedKey(connection), open: open, bind: bind}
}

func namedKey(connection string) string {
	if connection == "" {
		return "" // Forge rejects an empty module name during registration.
	}
	return name + "_" + connection
}

func (m *Module) Name() string { return m.name }

func (*Module) DependsOn() []string { return nil }

func (*Module) OptionalDependsOn() []string { return []string{"logger"} }

func (m *Module) ConfigSpec() forge.ConfigSpec {
	envPrefix := "FORGE_" + strings.ToUpper(m.name)
	return forge.ConfigSpec{
		Section: m.name, Schema: Config{},
		Defaults: Config{Config: database.DefaultConfig(), HealthRequired: true},
		Env: []config.EnvBinding{
			{Name: envPrefix + "_DSN", Key: m.name + ".dsn"},
			{Name: envPrefix + "_MAX_OPEN_CONNS", Key: m.name + ".max_open_conns"},
		},
	}
}

func (m *Module) Init(ctx context.Context, a *forge.App) error {
	var cfg Config
	if err := a.Config().Decode(m.name, &cfg); err != nil {
		return err
	}
	pool, err := database.Open(ctx, cfg.Config, m.open)
	if err != nil {
		return err
	}
	r := &resource{pool: pool}
	if m.bind != nil {
		sqldb, _ := pool.SQLDB()                             // not yet published or closed
		timeout, _ := time.ParseDuration(cfg.ConnectTimeout) // already validated
		bindCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		if err = bindCtx.Err(); err == nil {
			r.native, err = m.bind(bindCtx, sqldb)
			if err == nil {
				err = bindCtx.Err()
			}
		}
		if err != nil {
			return errors.Join(safeerr.Wrap("initialize database adapter", err), pool.Close())
		}
	}
	if err := a.Provide(m.name, r); err != nil {
		return errors.Join(err, pool.Close())
	}
	m.pool.Store(pool)
	m.required.Store(cfg.HealthRequired)
	return nil
}

func (*Module) Start(context.Context) error { return nil }

func (m *Module) Stop(ctx context.Context) error {
	if pool := m.pool.Swap(nil); pool != nil {
		return pool.CloseContext(ctx)
	}
	return nil
}

func (m *Module) Check(ctx context.Context) error {
	if pool := m.pool.Load(); pool != nil {
		return pool.Ping(ctx)
	}
	return forge.ErrResourceUnavailable
}

func (m *Module) HealthRequired() bool { return m.required.Load() }

func SQLDB(a *forge.App) (*sql.DB, error) {
	return sqlDB(a, name)
}

func NamedSQLDB(a *forge.App, connection string) (*sql.DB, error) {
	return sqlDB(a, namedKey(connection))
}

func sqlDB(a *forge.App, key string) (*sql.DB, error) {
	r, err := forge.Get[*resource](a, key)
	if err != nil {
		return nil, err
	}
	return r.pool.SQLDB()
}

func Native(a *forge.App) (any, error) {
	return nativeResource(a, name)
}

func NamedNative(a *forge.App, connection string) (any, error) {
	return nativeResource(a, namedKey(connection))
}

func nativeResource(a *forge.App, key string) (any, error) {
	r, err := forge.Get[*resource](a, key)
	if err != nil {
		return nil, err
	}
	if _, err := r.pool.SQLDB(); err != nil {
		return nil, err
	}
	return r.native, nil
}
