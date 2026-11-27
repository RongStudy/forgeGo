// Package database manages an explicit GORM/MySQL connection pool.
package database

import (
	"encoding/json"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/config"
	mysqlDriver "github.com/go-sql-driver/mysql"
)

// Config uses DSN authentication only; connection fields are not duplicated.
type Config struct {
	Enabled         bool   `toml:"enabled"`
	Driver          string `toml:"driver"`
	DSN             string `toml:"dsn"`
	MaxIdleConns    int    `toml:"max_idle_conns"`
	MaxOpenConns    int    `toml:"max_open_conns"`
	ConnMaxLifetime string `toml:"conn_max_lifetime"`
	ConnMaxIdleTime string `toml:"conn_max_idle_time"`
	ConnectTimeout  string `toml:"connect_timeout"`
	PingOnStart     bool   `toml:"ping_on_start"`
}

// DefaultConfig returns a disabled MySQL pool with bounded connection time.
func DefaultConfig() Config {
	return Config{Driver: "mysql", MaxIdleConns: 10, MaxOpenConns: 100, ConnMaxLifetime: "1h", ConnMaxIdleTime: "10m", ConnectTimeout: "5s", PingOnStart: true}
}

// Validate verifies syntax and pool bounds without establishing a connection.
func (c Config) Validate() error {
	if !c.Enabled {
		return nil
	}
	bad := func(f, r string) error { return &config.FieldError{Field: f, Reason: r} }
	if c.Driver != "mysql" {
		return bad("driver", "only mysql is supported")
	}
	if c.DSN == "" {
		return bad("dsn", "is required")
	}
	if _, e := mysqlDriver.ParseDSN(c.DSN); e != nil {
		return bad("dsn", "must be a valid MySQL DSN")
	}
	if c.MaxOpenConns < 1 || c.MaxIdleConns < 0 || c.MaxIdleConns > c.MaxOpenConns {
		return bad("max_open_conns", "pool limits must be positive and idle must not exceed open")
	}
	for _, item := range []struct {
		k, v     string
		positive bool
	}{{"connect_timeout", c.ConnectTimeout, true}, {"conn_max_lifetime", c.ConnMaxLifetime, false}, {"conn_max_idle_time", c.ConnMaxIdleTime, false}} {
		d, e := time.ParseDuration(item.v)
		if e != nil || d < 0 || item.positive && d == 0 {
			return bad(item.k, "must be a valid bounded duration")
		}
	}
	return nil
}
func (c Config) redacted() any {
	type view Config
	v := view(c)
	if v.DSN != "" {
		v.DSN = "[REDACTED]"
	}
	return v
}

// MarshalJSON redacts DSN diagnostics.
func (c Config) MarshalJSON() ([]byte, error) { return json.Marshal(c.redacted()) }

// String returns redacted JSON.
func (c Config) String() string { b, _ := c.MarshalJSON(); return string(b) }

// GoString returns redacted Go-syntax diagnostics.
func (c Config) GoString() string { return c.String() }
