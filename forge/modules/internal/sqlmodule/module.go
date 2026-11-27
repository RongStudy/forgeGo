// Package sqlmodule shares the SQL pool lifecycle between Forge adapters.
package sqlmodule

import (
	"context"
	"database/sql"
	"errors"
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
	open     database.OpenFunc
	bind     func(context.Context, *sql.DB) (any, error)
	pool     atomic.Pointer[database.Database]
	required atomic.Bool
}

func New(open database.OpenFunc, bind func(context.Context, *sql.DB) (any, error)) *Module {
	return &Module{open: open, bind: bind}
}

func (*Module) Name() string { return name }

func (*Module) DependsOn() []string { return nil }

func (*Module) OptionalDependsOn() []string { return []string{"logger"} }

func (*Module) ConfigSpec() forge.ConfigSpec {
	return forge.ConfigSpec{
		Section: name, Schema: Config{},
		Defaults: Config{Config: database.DefaultConfig(), HealthRequired: true},
		Env: []config.EnvBinding{
			{Name: "FORGE_DATABASE_DSN", Key: "database.dsn"},
			{Name: "FORGE_DATABASE_MAX_OPEN_CONNS", Key: "database.max_open_conns"},
		},
	}
}

func (m *Module) Init(ctx context.Context, a *forge.App) error {
	var cfg Config
	if err := a.Config().Decode(name, &cfg); err != nil {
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
	if err := a.Provide(name, r); err != nil {
		return errors.Join(err, pool.Close())
	}
	m.pool.Store(pool)
	m.required.Store(cfg.HealthRequired)
	return nil
}

func (*Module) Start(context.Context) error { return nil }

func (m *Module) Stop(context.Context) error {
	if pool := m.pool.Swap(nil); pool != nil {
		return pool.Close()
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
	r, err := forge.Get[*resource](a, name)
	if err != nil {
		return nil, err
	}
	return r.pool.SQLDB()
}

func Native(a *forge.App) (any, error) {
	r, err := forge.Get[*resource](a, name)
	if err != nil {
		return nil, err
	}
	if _, err := r.pool.SQLDB(); err != nil {
		return nil, err
	}
	return r.native, nil
}
