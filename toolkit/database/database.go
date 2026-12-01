package database

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"time"

	"github.com/RongStudy/forgeGo/internal/safeerr"
)

var (
	// ErrDisabled means a disabled component was not opened.
	ErrDisabled = errors.New("database is disabled")
	// ErrClosed means the database has been closed.
	ErrClosed = errors.New("database is closed")
	// ErrMissingOpener means no opener was supplied for an enabled database.
	ErrMissingOpener = errors.New("database pool opener is required")
	// ErrNilPool means the opener returned neither a pool nor an error.
	ErrNilPool = errors.New("database opener returned a nil pool")
)

// OpenFunc creates a new, exclusively owned pool, preferably without doing I/O.
// It must honor ctx for any blocking work and must not retain it. Open takes
// ownership of any non-nil pool returned, even on error. The opener controls
// driver-specific DSN validation and physical connection timeouts.
type OpenFunc func(ctx context.Context, cfg Config) (*sql.DB, error)

// Database owns its native database/sql pool. Do not copy it.
type Database struct {
	sql       *sql.DB
	timeout   time.Duration
	closed    atomic.Bool
	closeDone chan struct{}
	closeErr  error
}

// Open validates common settings, obtains an owned pool from the opener, and
// optionally performs a bounded startup Ping. It never migrates schema.
func Open(ctx context.Context, cfg Config, opener OpenFunc) (*Database, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if !cfg.Enabled {
		return nil, ErrDisabled
	}
	if e := cfg.Validate(); e != nil {
		return nil, e
	}
	if opener == nil {
		return nil, ErrMissingOpener
	}
	timeout, _ := time.ParseDuration(cfg.ConnectTimeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	sqldb, e := opener(ctx, cfg)
	if e == nil {
		e = ctx.Err()
	}
	if e != nil {
		if sqldb != nil {
			e = errors.Join(e, sqldb.Close())
		}
		return nil, safeerr.Wrap("open database pool", e)
	}
	if sqldb == nil {
		return nil, ErrNilPool
	}
	lifetime, _ := time.ParseDuration(cfg.ConnMaxLifetime)
	idle, _ := time.ParseDuration(cfg.ConnMaxIdleTime)
	sqldb.SetMaxOpenConns(cfg.MaxOpenConns)
	sqldb.SetMaxIdleConns(cfg.MaxIdleConns)
	sqldb.SetConnMaxLifetime(lifetime)
	sqldb.SetConnMaxIdleTime(idle)
	db := &Database{sql: sqldb, timeout: timeout, closeDone: make(chan struct{})}
	if cfg.PingOnStart {
		if e := db.Ping(ctx); e != nil {
			return nil, errors.Join(e, db.Close())
		}
	}
	return db, nil
}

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
	e := d.sql.PingContext(ctx)
	if e == nil {
		e = ctx.Err()
	}
	return safeerr.Wrap("ping database", e)
}

// Close closes the native pool once and returns a stable, sanitized error.
func (d *Database) Close() error {
	return d.CloseContext(context.Background())
}

// CloseContext starts closing the pool and waits for completion or ctx cancellation.
// A driver may finish closing after ctx expires. Close can still retrieve
// the final result, and concurrent callers share the same close operation.
func (d *Database) CloseContext(ctx context.Context) error {
	if d.closed.CompareAndSwap(false, true) {
		if ctx.Done() == nil {
			d.finishClose()
		} else {
			go d.finishClose()
		}
	}
	select {
	case <-d.closeDone:
		return d.closeErr
	default:
	}
	select {
	case <-d.closeDone:
		return d.closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (d *Database) finishClose() {
	d.closeErr = safeerr.Wrap("close database", d.sql.Close())
	close(d.closeDone)
}
