package config

import "context"

// Environment selects exactly one overlay directory, never a fallback chain.
type Environment string

const (
	// Development selects development configuration explicitly.
	Development Environment = "development"
	// Test selects isolated test configuration.
	Test Environment = "test"
	// Production selects production configuration, never development files.
	Production Environment = "production"
)

func (e Environment) valid() bool {
	return e == Development || e == Test || e == Production
}

// EnvBinding maps one environment variable to one dot-separated configuration key.
// No environment variables are imported without a binding. Names are exact and
// include any desired prefix, for example FORGE_DATABASE_DSN.
type EnvBinding struct {
	Name string
	Key  string
}

// LoadOptions describes a complete configuration load. BaseDir must exist;
// base and the selected environment subdirectories may be absent when defaults
// and validators permit it. Defaults and Overrides contain nested section maps,
// not flattened dotted keys. Inputs must not be mutated during Load.
type LoadOptions struct {
	BaseDir     string
	Environment Environment
	Defaults    map[string]any
	Env         []EnvBinding
	Overrides   map[string]any
	// NamedFiles declares opt-in, bounded named TOML sources for registered sections.
	NamedFiles []NamedFiles
	// SensitiveKeys augments built-in redaction with exact dot-separated paths.
	SensitiveKeys []string
}

// Validatable is an optional field/cross-field validator on a section struct.
// Validate must not change shared state and should return a safe FieldError.
type Validatable interface {
	Validate() error
}

// Validator checks relationships between sections before a snapshot is returned.
// Validators must not re-enter their Loader. Snapshots supplied to validators
// have their proposed version but cannot be published until Load succeeds.
type Validator func(context.Context, *Snapshot) error
