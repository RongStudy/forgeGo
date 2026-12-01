// Package gorm integrates a caller-selected GORM dialect into Forge.
package gorm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/forge/modules/internal/sqlmodule"
	"github.com/RongStudy/forgeGo/toolkit/database"
	"gorm.io/gorm"
	gormlog "gorm.io/gorm/logger"
)

var (
	// ErrMissingDialector means the caller did not provide a GORM dialect.
	ErrMissingDialector = errors.New("database GORM dialector is required")
	// ErrPoolMismatch means the dialector did not use the supplied SQL pool.
	ErrPoolMismatch = errors.New("GORM dialector must use the supplied database pool")
)

// DialectorFunc binds a fresh GORM dialect to the supplied SQL pool (for example
// via a dialect's Conn option). It must not supply another pool. Any blocking
// dialect initialization must honor ctx, which is valid only during Init.
type DialectorFunc func(ctx context.Context, pool *sql.DB) gorm.Dialector

// Config adds Forge readiness policy to the Toolkit pool configuration.
type Config = sqlmodule.Config

type module = sqlmodule.Module

// Module owns one SQL pool and exposes a GORM handle for that pool. Use New.
type Module struct{ *module }

// New constructs an unopened GORM module. The caller selects both the pool
// opener and the dialect. The module does not run migrations or log SQL.
func New(open database.OpenFunc, dialect DialectorFunc) *Module {
	return &Module{sqlmodule.New(open, bind(dialect))}
}

// NewNamed constructs an independent GORM pool for the database_<connection> section.
// The connection name must be nonempty and use lowercase letters, digits or underscores.
func NewNamed(connection string, open database.OpenFunc, dialect DialectorFunc) *Module {
	return &Module{sqlmodule.NewNamed(connection, open, bind(dialect))}
}

func bind(dialect DialectorFunc) func(context.Context, *sql.DB) (any, error) {
	return func(ctx context.Context, pool *sql.DB) (any, error) {
		if dialect == nil {
			return nil, ErrMissingDialector
		}
		d := dialect(ctx, pool)
		if d == nil {
			return nil, ErrMissingDialector
		}
		raw, err := gorm.Open(d, &gorm.Config{DisableAutomaticPing: true, Logger: gormlog.Discard})
		if err != nil {
			return nil, err
		}
		bound, err := raw.DB()
		if err != nil {
			return nil, errors.Join(ErrPoolMismatch, err)
		}
		if bound == nil {
			return nil, ErrPoolMismatch
		}
		if bound != pool {
			// A misconfigured dialect may have opened its own pool. Do not
			// publish it or leave a second pool running.
			return nil, errors.Join(ErrPoolMismatch, bound.Close())
		}
		return raw, nil
	}
}

// Get returns the native App-owned GORM handle without transferring ownership.
func Get(a *forge.App) (*gorm.DB, error) {
	return gormDB(sqlmodule.Native(a))
}

// GetNamed returns the App-owned GORM handle for one named module.
func GetNamed(a *forge.App, connection string) (*gorm.DB, error) {
	return gormDB(sqlmodule.NamedNative(a, connection))
}

func gormDB(native any, err error) (*gorm.DB, error) {
	if err != nil {
		return nil, err
	}
	if db, ok := native.(*gorm.DB); ok && db != nil {
		return db, nil
	}
	return nil, fmt.Errorf("%w: database has no GORM handle", forge.ErrResourceUnavailable)
}

// SQLDB returns the underlying App-owned database/sql pool. Do not close it.
func SQLDB(a *forge.App) (*sql.DB, error) { return sqlmodule.SQLDB(a) }

// NamedSQLDB returns the native App-owned pool for one named module.
func NamedSQLDB(a *forge.App, connection string) (*sql.DB, error) {
	return sqlmodule.NamedSQLDB(a, connection)
}
