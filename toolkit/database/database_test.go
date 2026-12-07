package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type connector struct {
	closed, pings atomic.Int32
	ping          func(context.Context) error
	close         func()
	closeErr      error
}

func (c *connector) Connect(context.Context) (driver.Conn, error) { return conn{c}, nil }
func (c *connector) Driver() driver.Driver                        { return testDriver{c} }

type testDriver struct{ c *connector }

func (d testDriver) Open(string) (driver.Conn, error) { return conn(d), nil }

type conn struct{ c *connector }

func (c conn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unexpected query") }
func (c conn) Begin() (driver.Tx, error)           { return nil, errors.New("unexpected transaction") }
func (c conn) Close() error {
	c.c.closed.Add(1)
	if c.c.close != nil {
		c.c.close()
	}
	return c.c.closeErr
}
func (c conn) Ping(ctx context.Context) error {
	c.c.pings.Add(1)
	if c.c.ping != nil {
		return c.c.ping(ctx)
	}
	return nil
}

func enabled() Config {
	c := DefaultConfig()
	c.Enabled = true
	return c
}

func TestPoolPingAndClose(t *testing.T) {
	c := enabled()
	c.DSN = "opaque:driver-specific"
	spy := new(connector)
	db, err := Open(t.Context(), c, func(ctx context.Context, got Config) (*sql.DB, error) {
		if _, ok := ctx.Deadline(); !ok || got != c {
			t.Fatal("opener did not receive a bounded context and original config")
		}
		return sql.OpenDB(spy), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	pool, err := db.SQLDB()
	if err != nil || pool.Stats().MaxOpenConnections != c.MaxOpenConns || spy.pings.Load() != 1 {
		t.Fatal("native pool limits or startup Ping missing", err)
	}
	if err := db.Ping(t.Context()); err != nil || spy.pings.Load() != 2 {
		t.Fatal("explicit Ping did not reach the pool", err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if spy.closed.Load() != 1 {
		t.Fatal("close is not idempotent")
	}
	if err := db.Ping(t.Context()); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := db.SQLDB(); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestCloseContextTimeoutPreservesFinalResult(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	defer finish()
	closeErr := errors.New("driver close failure")
	spy := &connector{closeErr: closeErr, close: func() {
		close(started)
		<-release
	}}
	db, err := Open(t.Context(), enabled(), func(context.Context, Config) (*sql.DB, error) {
		return sql.OpenDB(spy), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- db.CloseContext(ctx) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("driver close did not start")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected canceled wait, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("CloseContext waited on the driver after cancellation")
	}
	if _, err := db.SQLDB(); !errors.Is(err, ErrClosed) {
		t.Fatalf("pool remains accessible during close: %v", err)
	}
	finish()
	if err := db.Close(); !errors.Is(err, closeErr) || spy.closed.Load() != 1 {
		t.Fatalf("expected one driver close with its final error, got %d and %v", spy.closed.Load(), err)
	}
}

func TestDisabledAndInvalidConfigDoNotCallOpener(t *testing.T) {
	opener := func(context.Context, Config) (*sql.DB, error) {
		t.Fatal("unexpected opener call")
		return nil, nil
	}
	if _, err := Open(t.Context(), DefaultConfig(), opener); !errors.Is(err, ErrDisabled) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Open(ctx, enabled(), opener); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Config){
		"max open":  func(c *Config) { c.MaxOpenConns = 0 },
		"max idle":  func(c *Config) { c.MaxIdleConns = c.MaxOpenConns + 1 },
		"timeout":   func(c *Config) { c.ConnectTimeout = "0s" },
		"lifetime":  func(c *Config) { c.ConnMaxLifetime = "-1s" },
		"idle time": func(c *Config) { c.ConnMaxIdleTime = "invalid" },
	} {
		t.Run(name, func(t *testing.T) {
			c := enabled()
			mutate(&c)
			if _, err := Open(t.Context(), c, opener); err == nil {
				t.Fatal("accepted invalid pool settings")
			}
		})
	}
	if _, err := Open(t.Context(), enabled(), nil); !errors.Is(err, ErrMissingOpener) {
		t.Fatal(err)
	}
	if _, err := Open(t.Context(), enabled(), func(context.Context, Config) (*sql.DB, error) {
		return nil, nil
	}); !errors.Is(err, ErrNilPool) {
		t.Fatal(err)
	}
}

func TestOpenAndStartupPingFailuresCloseAndRedact(t *testing.T) {
	c := enabled()
	c.DSN = "secret-dsn"
	const secret = "secret-dsn"
	connectErr, closeErr := errors.New(secret+" connect"), errors.New(secret+" close")
	assertSafe := func(t *testing.T, err error) {
		t.Helper()
		if !errors.Is(err, connectErr) || !errors.Is(err, closeErr) {
			t.Fatalf("original causes lost: %v", err)
		}
		for _, format := range []string{"%v", "%+v", "%#v"} {
			if strings.Contains(fmt.Sprintf(format, err), secret) || strings.Contains(fmt.Sprintf(format, c), secret) {
				t.Fatal("sensitive information leaked")
			}
		}
	}
	t.Run("opener returns a partial pool", func(t *testing.T) {
		spy := &connector{closeErr: closeErr}
		_, err := Open(t.Context(), c, func(ctx context.Context, _ Config) (*sql.DB, error) {
			pool := sql.OpenDB(spy)
			if err := pool.PingContext(ctx); err != nil {
				t.Fatal(err)
			}
			return pool, connectErr
		})
		assertSafe(t, err)
		if spy.closed.Load() != 1 {
			t.Fatal("partial pool not closed")
		}
	})
	t.Run("startup Ping fails", func(t *testing.T) {
		spy := &connector{ping: func(context.Context) error { return connectErr }, closeErr: closeErr}
		_, err := Open(t.Context(), c, func(context.Context, Config) (*sql.DB, error) {
			return sql.OpenDB(spy), nil
		})
		assertSafe(t, err)
		if spy.closed.Load() != 1 {
			t.Fatal("pool not closed after startup Ping failure")
		}
	})
}

func TestOpenAndPingUseBoundedContexts(t *testing.T) {
	c := enabled()
	c.ConnectTimeout = "25ms"
	t.Run("late opener result is closed", func(t *testing.T) {
		c := c
		c.PingOnStart = false
		spy := new(connector)
		pool := sql.OpenDB(spy)
		_, err := Open(t.Context(), c, func(ctx context.Context, _ Config) (*sql.DB, error) {
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
				t.Fatal("opener was not bounded")
			}
			return pool, nil
		})
		if !errors.Is(err, context.DeadlineExceeded) || pool.PingContext(t.Context()) == nil || spy.pings.Load() != 0 {
			t.Fatal("expired opener returned a usable pool", err)
		}
	})
	t.Run("lazy open and health check", func(t *testing.T) {
		c := c
		c.PingOnStart = false
		spy := &connector{ping: func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
				return errors.New("ping was not bounded")
			}
		}}
		db, err := Open(t.Context(), c, func(context.Context, Config) (*sql.DB, error) {
			return sql.OpenDB(spy), nil
		})
		if err != nil || spy.pings.Load() != 0 {
			t.Fatal("unexpected startup Ping", err)
		}
		defer func() {
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		}()
		if err := db.Ping(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
}
