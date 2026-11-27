// Package database manages database/sql pools without choosing a driver or ORM.
package database

import (
	"encoding/json"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/config"
)

// Config contains common pool settings. The opener interprets DSN, if used.
type Config struct {
	Enabled         bool   `toml:"enabled"`
	DSN             string `toml:"dsn"`
	MaxIdleConns    int    `toml:"max_idle_conns"`
	MaxOpenConns    int    `toml:"max_open_conns"`
	ConnMaxLifetime string `toml:"conn_max_lifetime"`
	ConnMaxIdleTime string `toml:"conn_max_idle_time"`
	ConnectTimeout  string `toml:"connect_timeout"`
	PingOnStart     bool   `toml:"ping_on_start"`
}

// DefaultConfig returns defaults for a pool that is disabled until opted in.
func DefaultConfig() Config {
	return Config{MaxIdleConns: 10, MaxOpenConns: 100, ConnMaxLifetime: "1h", ConnMaxIdleTime: "10m", ConnectTimeout: "5s", PingOnStart: true}
}

// Validate verifies the common timeouts and pool bounds without opening a pool.
func (c Config) Validate() error {
	if !c.Enabled {
		return nil
	}
	bad := func(f, r string) error { return &config.FieldError{Field: f, Reason: r} }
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
