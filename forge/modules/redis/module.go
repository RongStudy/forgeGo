// Package redis integrates the Toolkit single-node Redis client into Forge.
package redis

import (
	"context"
	"sync/atomic"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/toolkit/config"
	client "github.com/RongStudy/forgeGo/toolkit/redis"
	native "github.com/redis/go-redis/v9"
)

// Config adds Forge readiness policy to the Toolkit client configuration.
type Config struct {
	client.Config
	HealthRequired bool `toml:"health_required"`
}

// Module owns one native Redis client when enabled.
type Module struct {
	client   atomic.Pointer[client.Client]
	required atomic.Bool
}

// New constructs an unopened Redis module.
func New() *Module { return &Module{} }

// Name is the redis module and resource key.
func (*Module) Name() string { return "redis" }

// DependsOn declares no hard dependencies.
func (*Module) DependsOn() []string { return nil }

// OptionalDependsOn keeps an installed logger alive through Redis closure.
func (*Module) OptionalDependsOn() []string { return []string{"logger"} }

// ConfigSpec declares strict settings and explicit connection override keys.
func (*Module) ConfigSpec() forge.ConfigSpec {
	return forge.ConfigSpec{Section: "redis", Schema: Config{}, Defaults: Config{Config: client.DefaultConfig(), HealthRequired: true}, Env: []config.EnvBinding{{Name: "FORGE_REDIS_ADDR", Key: "redis.addr"}, {Name: "FORGE_REDIS_USERNAME", Key: "redis.username"}, {Name: "FORGE_REDIS_PASSWORD", Key: "redis.password"}}}
}

// Init creates and publishes the Redis wrapper and native command API.
func (m *Module) Init(ctx context.Context, a *forge.App) error {
	var c Config
	if err := a.Config().Decode("redis", &c); err != nil {
		return err
	}
	r, err := client.Open(ctx, c.Config)
	if err != nil {
		return err
	}
	m.client.Store(r)
	m.required.Store(c.HealthRequired)
	return a.Provide("redis", r)
}

// Start is a no-op; the client was prepared during Init.
func (*Module) Start(context.Context) error { return nil }

// Stop closes the client and its pool after HTTP has drained.
func (m *Module) Stop(context.Context) error {
	if r := m.client.Swap(nil); r != nil {
		return r.Close()
	}
	return nil
}

// Check performs a bounded Redis Ping.
func (m *Module) Check(ctx context.Context) error {
	if r := m.client.Load(); r != nil {
		return r.Ping(ctx)
	}
	return forge.ErrResourceUnavailable
}

// HealthRequired reports whether Redis failure blocks readiness.
func (m *Module) HealthRequired() bool { return m.required.Load() }

// Get returns the native App-owned Redis command client.
func Get(a *forge.App) (native.UniversalClient, error) {
	r, err := forge.Get[*client.Client](a, "redis")
	if err != nil {
		return nil, err
	}
	return r.Raw(), nil
}
