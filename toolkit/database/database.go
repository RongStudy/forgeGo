package database

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/internal/safeerr"
	mysqlDriver "github.com/go-sql-driver/mysql"
	mysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	gormlog "gorm.io/gorm/logger"
)

var (
	// ErrDisabled means a disabled component was not opened.
	ErrDisabled = errors.New("database is disabled")
	// ErrClosed means the database has been closed.
	ErrClosed = errors.New("database is closed")
)

// Database owns its native GORM and database/sql pool. Do not copy it.
type Database struct {
	raw      *gorm.DB
	sql      *sql.DB
	timeout  time.Duration
	once     sync.Once
	closed   atomic.Bool
	closeErr error
}

// Open validates before creating a lazy pool and optionally performs a bounded
// startup Ping. It never migrates schema and never logs SQL or parameters.
func Open(ctx context.Context, cfg Config) (*Database, error) { return open(ctx, cfg, sql.Open) }
func open(ctx context.Context, cfg Config, opener func(string, string) (*sql.DB, error)) (*Database, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if !cfg.Enabled {
		return nil, ErrDisabled
	}
	if e := cfg.Validate(); e != nil {
		return nil, e
	}
	dsn, _ := mysqlDriver.ParseDSN(cfg.DSN)
	timeout, _ := time.ParseDuration(cfg.ConnectTimeout)
	// connect_timeout bounds only establishing a connection. Per-query read and
	// write deadlines are deliberately not derived from it: long queries must be
	// bounded by the caller's Context or explicit readTimeout/writeTimeout DSN
	// parameters. An explicit DSN timeout parameter is respected.
	if dsn.Timeout == 0 {
		dsn.Timeout = timeout
	}
	sqldb, e := opener("mysql", dsn.FormatDSN())
	if e != nil {
		return nil, safeerr.Wrap("open MySQL pool", e)
	}
	lifetime, _ := time.ParseDuration(cfg.ConnMaxLifetime)
	idle, _ := time.ParseDuration(cfg.ConnMaxIdleTime)
	sqldb.SetMaxOpenConns(cfg.MaxOpenConns)
	sqldb.SetMaxIdleConns(cfg.MaxIdleConns)
	sqldb.SetConnMaxLifetime(lifetime)
	sqldb.SetConnMaxIdleTime(idle)
	raw, e := gorm.Open(mysql.New(mysql.Config{Conn: sqldb, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true, Logger: gormlog.Discard})
	if e != nil {
		return nil, safeerr.Wrap("initialize GORM", errors.Join(e, sqldb.Close()))
	}
	db := &Database{raw: raw, sql: sqldb, timeout: timeout}
	if cfg.PingOnStart {
		if e := db.Ping(ctx); e != nil {
			return nil, errors.Join(e, db.Close())
		}
	}
	return db, nil
}

// GORM exposes the native object. Callers must not close the App-owned pool.
func (d *Database) GORM() *gorm.DB { return d.raw }

// SQLDB exposes the native pool while it is open.
func (d *Database) SQLDB() (*sql.DB, error) {
	if d.closed.Load() {
		return nil, ErrClosed
	}
	return d.sql, nil
}

// Ping checks readiness under both the caller's context and connection timeout.
func (d *Database) Ping(ctx context.Context) error {
	if d.closed.Load() {
		return ErrClosed
	}
	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	return safeerr.Wrap("ping MySQL", d.sql.PingContext(ctx))
}

// Close closes the native pool once and returns a stable, sanitized error.
func (d *Database) Close() error {
	d.once.Do(func() { d.closed.Store(true); d.closeErr = safeerr.Wrap("close MySQL", d.sql.Close()) })
	return d.closeErr
}
