package forge

import "errors"

var (
	// ErrModuleNotRegistered identifies an unavailable module.
	ErrModuleNotRegistered = errors.New("module is not registered")
	// ErrModuleDisabled identifies a module that configuration disabled.
	ErrModuleDisabled = errors.New("module is disabled")
	// ErrModuleDuplicate identifies a duplicate module or configuration section.
	ErrModuleDuplicate = errors.New("duplicate module or section")
	// ErrModuleDependencyMissing identifies an unavailable hard dependency.
	ErrModuleDependencyMissing = errors.New("module dependency is missing or disabled")
	// ErrModuleCycle identifies a dependency cycle.
	ErrModuleCycle = errors.New("module dependency cycle")
	// ErrModuleInvalid identifies a malformed module or configuration declaration.
	ErrModuleInvalid = errors.New("invalid module declaration")
	// ErrResourceUnavailable identifies a module that has not published a resource.
	ErrResourceUnavailable = errors.New("module resource is unavailable")
	// ErrAppAlreadyRunning rejects a second startup attempt.
	ErrAppAlreadyRunning = errors.New("app already started or stopped")
	// ErrAppNotRunning identifies calls requiring a running app.
	ErrAppNotRunning = errors.New("app is not running")
	// ErrDevelopmentFeatureUnavailable identifies a disallowed development feature.
	ErrDevelopmentFeatureUnavailable = errors.New("development feature unavailable")
	// ErrRestartRequired identifies static configuration changes.
	ErrRestartRequired = errors.New("configuration change requires restart")
)
