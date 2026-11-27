// Package gorm integrates the Toolkit MySQL/GORM pool into Forge.
package gorm

import (
	"context"
	"database/sql"
	"sync/atomic"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/toolkit/config"
	"github.com/RongStudy/forgeGo/toolkit/database"
	"gorm.io/gorm"
)

// Config adds Forge readiness policy to the Toolkit pool configuration.
type Config struct {
	database.Config
	HealthRequired bool `toml:"health_required"`
}

// Module owns one MySQL pool, initialized only when explicitly enabled.
type Module struct {
	db       atomic.Pointer[database.Database]
	required atomic.Bool
}

// New constructs an unopened MySQL module.
func New() *Module { return &Module{} }

// Name is the database module and resource key.
func (*Module) Name() string { return "database" }

// DependsOn declares no hard dependencies.
func (*Module) DependsOn() []string { return nil }

// OptionalDependsOn ensures an installed logger outlives the pool.
func (*Module) OptionalDependsOn() []string { return []string{"logger"} }

// ConfigSpec declares strict MySQL settings and the DSN environment mapping.
func (*Module) ConfigSpec() forge.ConfigSpec {
	return forge.ConfigSpec{Section: "database", Schema: Config{}, Defaults: Config{Config: database.DefaultConfig(), HealthRequired: true}, Env: []config.EnvBinding{{Name: "FORGE_DATABASE_DSN", Key: "database.dsn"}, {Name: "FORGE_DATABASE_MAX_OPEN_CONNS", Key: "database.max_open_conns"}}}
}

// Init creates the pool and publishes it without migrations.
func (m *Module) Init(ctx context.Context, a *forge.App) error {
	var c Config
	if err := a.Config().Decode("database", &c); err != nil {
		return err
	}
	db, err := database.Open(ctx, c.Config)
	if err != nil {
		return err
	}
	m.db.Store(db)
	m.required.Store(c.HealthRequired)
	return a.Provide("database", db)
}

// Start is a no-op; the pool was prepared during Init.
func (*Module) Start(context.Context) error { return nil }

// Stop closes the pool after HTTP has drained.
func (m *Module) Stop(context.Context) error {
	if db := m.db.Swap(nil); db != nil {
		return db.Close()
	}
	return nil
}

// Check performs a bounded MySQL Ping through the Toolkit pool.
func (m *Module) Check(ctx context.Context) error {
	if db := m.db.Load(); db != nil {
		return db.Ping(ctx)
	}
	return forge.ErrResourceUnavailable
}

// HealthRequired reports whether pool failures block readiness.
func (m *Module) HealthRequired() bool { return m.required.Load() }

// Get returns the native App-owned GORM handle.
func Get(a *forge.App) (*gorm.DB, error) {
	db, err := forge.Get[*database.Database](a, "database")
	if err != nil {
		return nil, err
	}
	return db.GORM(), nil
}

// SQLDB returns the native App-owned database/sql pool.
func SQLDB(a *forge.App) (*sql.DB, error) {
	db, err := forge.Get[*database.Database](a, "database")
	if err != nil {
		return nil, err
	}
	return db.SQLDB()
}
