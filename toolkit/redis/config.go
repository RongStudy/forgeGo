// Package redis manages a single-node go-redis client with explicit ownership.
package redis

import (
	"encoding/json"
	"math"
	"net"
	"strconv"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/config"
)

// Config describes a single-node Redis connection. No key prefix is added.
type Config struct {
	Enabled        bool   `toml:"enabled"`
	Mode           string `toml:"mode"`
	Addr           string `toml:"addr"`
	Username       string `toml:"username"`
	Password       string `toml:"password"`
	DB             int    `toml:"db"`
	PoolSize       int    `toml:"pool_size"`
	MinIdleConns   int    `toml:"min_idle_conns"`
	DialTimeout    string `toml:"dial_timeout"`
	ReadTimeout    string `toml:"read_timeout"`
	WriteTimeout   string `toml:"write_timeout"`
	PoolTimeout    string `toml:"pool_timeout"`
	ConnectTimeout string `toml:"connect_timeout"`
	MaxRetries     int    `toml:"max_retries"`
	PingOnStart    bool   `toml:"ping_on_start"`
}

// DefaultConfig returns disabled single-node settings with bounded I/O/retries.
func DefaultConfig() Config {
	return Config{Mode: "single", Addr: "127.0.0.1:6379", PoolSize: 20, MinIdleConns: 0, DialTimeout: "3s", ReadTimeout: "2s", WriteTimeout: "2s", PoolTimeout: "4s", ConnectTimeout: "5s", MaxRetries: 2, PingOnStart: true}
}

// Validate checks endpoint, pool and duration rules without opening resources.
func (c Config) Validate() error {
	if !c.Enabled {
		return nil
	}
	bad := func(f, r string) error { return &config.FieldError{Field: f, Reason: r} }
	if c.Mode != "single" {
		return bad("mode", "only single-node mode is supported")
	}
	host, port, e := net.SplitHostPort(c.Addr)
	p, portErr := strconv.ParseUint(port, 10, 16)
	if e != nil || host == "" || portErr != nil || p == 0 {
		return bad("addr", "must be host:port")
	}
	if c.DB < 0 {
		return bad("db", "must be non-negative")
	}
	if c.PoolSize < 1 || c.PoolSize > math.MaxInt32 {
		return bad("pool_size", "must be between 1 and 2147483647")
	}
	if c.MinIdleConns < 0 || c.MinIdleConns > c.PoolSize {
		return bad("pool_size", "pool size must be positive and include minimum idle")
	}
	if c.MaxRetries < 0 || c.MaxRetries > 10 {
		return bad("max_retries", "must be between zero and ten")
	}
	for _, item := range []struct{ k, v string }{{"dial_timeout", c.DialTimeout}, {"read_timeout", c.ReadTimeout}, {"write_timeout", c.WriteTimeout}, {"pool_timeout", c.PoolTimeout}, {"connect_timeout", c.ConnectTimeout}} {
		d, e := time.ParseDuration(item.v)
		if e != nil || d <= 0 {
			return bad(item.k, "must be a positive duration")
		}
	}
	return nil
}

// MarshalJSON redacts credentials before encoding diagnostics.
func (c Config) MarshalJSON() ([]byte, error) {
	type view Config
	v := view(c)
	if v.Password != "" {
		v.Password = "[REDACTED]"
	}
	return json.Marshal(v)
}

// String returns sanitized JSON.
func (c Config) String() string { b, _ := c.MarshalJSON(); return string(b) }

// GoString also redacts Go-syntax diagnostics.
func (c Config) GoString() string { return c.String() }
