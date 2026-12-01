package forge

import (
	"context"

	"github.com/RongStudy/forgeGo/toolkit/config"
)

// Module is an explicitly registered, single-use application component.
// Init allocates and publishes owned resources without starting listeners;
// Start begins service; Stop must honor ctx and be safe after attempted Init,
// including partial Init/Start failure. Callbacks must not re-enter lifecycle
// methods. Register independent instances for independent Apps.
type Module interface {
	Name() string
	DependsOn() []string
	Init(context.Context, *App) error
	Start(context.Context) error
	Stop(context.Context) error
}

// ConfigSpec declares a module's strict section schema, defaults and bindings.
// Schema must define an enabled bool. Inputs must remain immutable after New.
type ConfigSpec struct {
	Section    string
	Schema     any
	Defaults   any
	Env        []config.EnvBinding
	NamedFiles *config.NamedFiles
}

// ConfiguredModule opts into configuration-based activation. A Module without
// this interface is unconditionally enabled when explicitly registered.
type ConfiguredModule interface{ ConfigSpec() ConfigSpec }

// PreflightModule checks an enabled module's configuration against its
// registered options. The callback may inspect the App configuration and must
// not initialize resources, perform external I/O, or change the App or module.
type PreflightModule interface {
	Preflight(context.Context, *App) error
}

// OptionalDependencies requests ordering after present, enabled modules only.
type OptionalDependencies interface{ OptionalDependsOn() []string }

// HealthModule exposes a bounded readiness probe; non-required checks are
// reported but do not affect the aggregate readiness result.
type HealthModule interface {
	Check(context.Context) error
	HealthRequired() bool
}

// StartedNotifier receives a best-effort notification after App.Start has
// succeeded and released the lifecycle lock. Use it for diagnostics that may
// block on an external sink, never inside Init or Start. Started runs on the
// caller of Start or RunContext, may overlap shutdown, and must not call
// lifecycle methods or depend on resources remaining open while it runs.
type StartedNotifier interface{ Started(context.Context) }
