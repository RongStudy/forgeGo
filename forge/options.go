package forge

import (
	"log/slog"

	"github.com/RongStudy/forgeGo/toolkit/config"
)

type options struct {
	load       config.LoadOptions
	envName    string
	modules    []Module
	fallback   *slog.Logger
	validators []config.Validator
	schemas    map[string]any
	dynamic    []string
}

// Option configures New without starting resources.
type Option func(*options)

// WithConfigDir selects the root containing base and environment directories.
func WithConfigDir(path string) Option { return func(o *options) { o.load.BaseDir = path } }

// WithEnvironment selects an explicit environment instead of any environment variable.
// The development environment requires a build with the dev tag.
func WithEnvironment(e config.Environment) Option { return func(o *options) { o.load.Environment = e } }

// WithEnvironmentFromEnv selects the environment variable name (default FORGE_ENV).
func WithEnvironmentFromEnv(name string) Option {
	return func(o *options) { o.envName = name; o.load.Environment = "" }
}

// WithModules registers fresh module instances in stable registration order.
func WithModules(modules ...Module) Option {
	return func(o *options) { o.modules = append(o.modules, modules...) }
}

// WithOverrides applies explicit highest-priority nested configuration values.
// Callers must not mutate the supplied inputs after New.
func WithOverrides(values map[string]any) Option {
	return func(o *options) { o.load.Overrides = values }
}

// WithBindings adds explicit mappings for registered app or business sections.
func WithBindings(bindings ...config.EnvBinding) Option {
	return func(o *options) { o.load.Env = append(o.load.Env, bindings...) }
}

// WithSensitiveKeys adds application-specific secret configuration paths.
func WithSensitiveKeys(paths ...string) Option {
	return func(o *options) { o.load.SensitiveKeys = append(o.load.SensitiveKeys, paths...) }
}

// WithValidators adds cross-section checks before a snapshot can be published.
func WithValidators(validators ...config.Validator) Option {
	return func(o *options) { o.validators = append(o.validators, validators...) }
}

// WithSchemas registers strict business-only configuration schemas.
func WithSchemas(schemas map[string]any) Option {
	return func(o *options) {
		if o.schemas == nil {
			o.schemas = make(map[string]any)
		}
		for name, schema := range schemas {
			o.schemas[name] = schema
		}
	}
}

// WithDynamicSections allows selected business-only sections registered with
// WithSchemas to change in development snapshots. Module and app sections
// define their own policies and cannot be marked dynamic here.
func WithDynamicSections(sections ...string) Option {
	return func(o *options) { o.dynamic = append(o.dynamic, sections...) }
}

// WithFallbackLogger selects an instance-local diagnostic logger for use before
// the application logger is published, or when it is disabled/unregistered.
func WithFallbackLogger(l *slog.Logger) Option { return func(o *options) { o.fallback = l } }
