package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

type connector struct {
	closed, pings *atomic.Int32
	err           error
}

func (c connector) Connect(context.Context) (driver.Conn, error) { return conn{c}, nil }
func (c connector) Driver() driver.Driver                        { return testDriver{c} }

type testDriver struct{ c connector }

func (d testDriver) Open(string) (driver.Conn, error) { return conn{d.c}, nil }

type conn struct{ c connector }

func (c conn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unexpected query") }
func (c conn) Begin() (driver.Tx, error)           { return nil, errors.New("unexpected transaction") }
func (c conn) Close() error                        { c.c.closed.Add(1); return nil }
func (c conn) Ping(context.Context) error          { c.c.pings.Add(1); return c.c.err }
func enabled() Config {
	c := DefaultConfig()
	c.Enabled = true
	c.DSN = "user:hidden-password@tcp(127.0.0.1:3306)/test"
	return c
}
func TestPoolPingAndClose(t *testing.T) {
	c := enabled()
	var closes, pings atomic.Int32
	db, e := open(context.Background(), c, func(string, string) (*sql.DB, error) { return sql.OpenDB(connector{&closes, &pings, nil}), nil })
	if e != nil {
		t.Fatal(e)
	}
	if db.GORM() == nil || pings.Load() != 1 {
		t.Fatal("native object or startup Ping missing")
	}
	raw, e := db.SQLDB()
	if e != nil || raw.Stats().MaxOpenConnections != 100 {
		t.Fatal("pool limits")
	}
	if e := db.Ping(context.Background()); e != nil {
		t.Fatal(e)
	}
	if e := db.Close(); e != nil {
		t.Fatal(e)
	}
	_ = db.Close()
	if closes.Load() != 1 {
		t.Fatal("close is not idempotent")
	}
	if e := db.Ping(context.Background()); !errors.Is(e, ErrClosed) {
		t.Fatal(e)
	}
	if _, e := db.SQLDB(); !errors.Is(e, ErrClosed) {
		t.Fatal(e)
	}
}
func TestDisabledFailureAndRedaction(t *testing.T) {
	c := DefaultConfig()
	called := false
	opener := func(string, string) (*sql.DB, error) { called = true; return nil, errors.New("hidden-password") }
	if _, e := open(context.Background(), c, opener); !errors.Is(e, ErrDisabled) || called {
		t.Fatal("disabled opened pool")
	}
	c = enabled()
	if _, e := open(context.Background(), c, opener); e == nil || strings.Contains(fmt.Sprintf("%#v", e), "hidden-password") {
		t.Fatal("unsafe open error")
	}
	for _, f := range []string{"%v", "%+v", "%#v"} {
		if strings.Contains(fmt.Sprintf(f, c), "hidden-password") {
			t.Fatal("DSN leaked")
		}
	}
	var closes, pings atomic.Int32
	sentinel := errors.New("hidden-password")
	_, e := open(context.Background(), c, func(string, string) (*sql.DB, error) { return sql.OpenDB(connector{&closes, &pings, sentinel}), nil })
	if !errors.Is(e, sentinel) || closes.Load() != 1 || strings.Contains(e.Error(), "hidden-password") {
		t.Fatal("failed startup did not close safely")
	}
}

// connect_timeout must bound only dialing; it must not become a per-query
// read/write deadline, and an explicit DSN timeout must be respected.
func TestConnectTimeoutDoesNotBoundQueries(t *testing.T) {
	for _, tc := range []struct {
		name, dsn string
		wantDial  time.Duration
		wantRead  time.Duration
		wantWrite time.Duration
	}{
		{"default", "user:pw@tcp(127.0.0.1:3306)/test", 3 * time.Second, 0, 0},
		{"explicit dial", "user:pw@tcp(127.0.0.1:3306)/test?timeout=9s", 9 * time.Second, 0, 0},
		{"explicit io", "user:pw@tcp(127.0.0.1:3306)/test?readTimeout=30s&writeTimeout=40s", 3 * time.Second, 30 * time.Second, 40 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := enabled()
			c.DSN, c.ConnectTimeout, c.PingOnStart = tc.dsn, "3s", false
			var gotDSN string
			var closes, pings atomic.Int32
			db, e := open(context.Background(), c, func(_, dsn string) (*sql.DB, error) {
				gotDSN = dsn
				return sql.OpenDB(connector{&closes, &pings, nil}), nil
			})
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			parsed, e := mysqlDriver.ParseDSN(gotDSN)
			if e != nil {
				t.Fatal(e)
			}
			if parsed.Timeout != tc.wantDial || parsed.ReadTimeout != tc.wantRead || parsed.WriteTimeout != tc.wantWrite {
				t.Fatalf("timeouts dial=%v read=%v write=%v", parsed.Timeout, parsed.ReadTimeout, parsed.WriteTimeout)
			}
		})
	}
}
func TestValidation(t *testing.T) {
	for i := range 7 {
		c := enabled()
		switch i {
		case 0:
			c.Driver = "postgres"
		case 1:
			c.DSN = ""
		case 2:
			c.DSN = "hidden-password-invalid"
		case 3:
			c.MaxOpenConns = 0
		case 4:
			c.MaxIdleConns = 101
		case 5:
			c.ConnectTimeout = "0s"
		case 6:
			c.ConnMaxLifetime = "-1s"
		}
		if c.Validate() == nil {
			t.Fatalf("accepted bad config %d", i)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := Open(ctx, enabled()); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
func TestMySQLIntegration(t *testing.T) {
	dsn := os.Getenv("FORGE_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set FORGE_TEST_MYSQL_DSN to run real MySQL integration")
	}
	c := enabled()
	c.DSN = dsn
	db, e := Open(context.Background(), c)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var one int
	if e := db.GORM().Raw("SELECT 1").Scan(&one).Error; e != nil || one != 1 {
		t.Fatal("native query failed")
	}
	if e := db.GORM().WithContext(context.Background()).Transaction(func(tx *gorm.DB) error { return tx.Exec("SELECT 1").Error }); e != nil {
		t.Fatal(e)
	}
}
