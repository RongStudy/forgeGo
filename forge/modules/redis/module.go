// Package redis integrates the Toolkit single-node Redis client into Forge.
package redis

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync/atomic"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/toolkit/config"
	client "github.com/RongStudy/forgeGo/toolkit/redis"
	native "github.com/redis/go-redis/v9"
)

const defaultName = "redis"

var namedModule = regexp.MustCompile(`^redis_[a-z][a-z0-9_]*$`)

// Config adds Forge readiness policy to the Toolkit client configuration.
type Config struct {
	client.Config
	HealthRequired bool `toml:"health_required"`
}

// Module owns one native Redis client when enabled.
type Module struct {
	name     string
	client   atomic.Pointer[client.Client]
	required atomic.Bool
}

// New constructs an unopened Redis module.
func New() *Module { return &Module{} }

// NewNamed constructs an unopened module for the redis_<connection> section.
// The connection name must start with a lowercase letter and contain only
// lowercase ASCII letters, digits, and underscores.
func NewNamed(connection string) *Module { return &Module{name: namedKey(connection)} }

func namedKey(connection string) string { return defaultName + "_" + connection }

// Name returns the module and resource key, or an empty name for invalid input.
func (m *Module) Name() string {
	if m.name == "" {
		return defaultName
	}
	if !namedModule.MatchString(m.name) {
		return ""
	}
	return m.name
}

// DependsOn declares no hard dependencies.
func (*Module) DependsOn() []string { return nil }

// OptionalDependsOn keeps an installed logger alive through Redis closure.
func (*Module) OptionalDependsOn() []string { return []string{"logger"} }

// ConfigSpec declares strict settings and explicit connection override keys.
func (m *Module) ConfigSpec() forge.ConfigSpec {
	name := m.Name()
	envPrefix := "FORGE_" + strings.ToUpper(name)
	return forge.ConfigSpec{
		Section: name, Schema: Config{},
		Defaults: Config{Config: client.DefaultConfig(), HealthRequired: true},
		Env: []config.EnvBinding{
			{Name: envPrefix + "_ADDR", Key: name + ".addr"},
			{Name: envPrefix + "_USERNAME", Key: name + ".username"},
			{Name: envPrefix + "_PASSWORD", Key: name + ".password"},
		},
	}
}

// Init creates and publishes the Redis wrapper and native command API.
func (m *Module) Init(ctx context.Context, a *forge.App) error {
	name := m.Name()
	var c Config
	if err := a.Config().Decode(name, &c); err != nil {
		return err
	}
	r, err := client.Open(ctx, c.Config)
	if err != nil {
		return err
	}
	if err := a.Provide(name, r); err != nil {
		return errors.Join(err, r.Close())
	}
	m.client.Store(r)
	m.required.Store(c.HealthRequired)
	return nil
}

// Start is a no-op; the client was prepared during Init.
func (*Module) Start(context.Context) error { return nil }

// Stop closes the client and its pool after HTTP has drained.
func (m *Module) Stop(ctx context.Context) error {
	if r := m.client.Swap(nil); r != nil {
		return r.CloseContext(ctx)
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

// Get returns the native App-owned client for the default redis module.
func Get(a *forge.App) (native.UniversalClient, error) {
	return get(a, defaultName)
}

// GetNamed returns the native App-owned client for the exact connection name.
func GetNamed(a *forge.App, connection string) (native.UniversalClient, error) {
	name := namedKey(connection)
	if !namedModule.MatchString(name) {
		return nil, forge.ErrModuleInvalid
	}
	return get(a, name)
}

func get(a *forge.App, name string) (native.UniversalClient, error) {
	r, err := forge.Get[*client.Client](a, name)
	if err != nil {
		return nil, err
	}
	return r.Raw(), nil
}
