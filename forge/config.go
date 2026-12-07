package forge

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/config"
)

const defaultHealthTotalTimeout = "5s"

// AppConfig contains common static settings, independent of optional adapters.
type AppConfig struct {
	Name               string `toml:"name"`
	Version            string `toml:"version"`
	ShutdownTimeout    string `toml:"shutdown_timeout"`
	HealthTimeout      string `toml:"health_timeout"`
	HealthTotalTimeout string `toml:"health_total_timeout"`
	ConfigWatch        bool   `toml:"config_watch"`
}

// Validate checks required identity and deadline settings.
func (c AppConfig) Validate() error {
	if c.Name == "" {
		return &config.FieldError{Field: "name", Reason: "is required"}
	}
	if c.HealthTotalTimeout == "" {
		c.HealthTotalTimeout = defaultHealthTotalTimeout
	}
	for _, v := range []struct{ field, value string }{
		{"shutdown_timeout", c.ShutdownTimeout}, {"health_timeout", c.HealthTimeout}, {"health_total_timeout", c.HealthTotalTimeout},
	} {
		d, e := time.ParseDuration(v.value)
		if e != nil || d <= 0 {
			return &config.FieldError{Field: v.field, Reason: "must be a positive duration"}
		}
	}
	return nil
}

type unavailableConfig struct {
	Enabled bool `toml:"enabled"`
}
type builtin struct{ name, section string }

var builtins = []builtin{{"logger", "logger"}, {"gin", "server"}, {"database", "database"}, {"redis", "redis"}, {"httpclient", "httpclient"}}

func assembleConfig(ctx context.Context, o *options, ordered []*entry) (*config.Loader, *config.Store, AppConfig, []string, error) {
	load := &o.load
	if load.BaseDir != "" {
		absolute, err := filepath.Abs(load.BaseDir)
		if err != nil {
			return nil, nil, AppConfig{}, nil, &config.Error{Kind: config.ErrSource, Source: load.BaseDir}
		}
		load.BaseDir = absolute
	}
	if load.Environment == "" {
		if value, set := os.LookupEnv(o.envName); set {
			if value == "" {
				return nil, nil, AppConfig{}, nil, config.ErrEnvironment
			}
			load.Environment = config.Environment(value)
		} else if developmentBuild {
			load.Environment = config.Development
		}
	}
	if !developmentBuild && load.Environment == config.Development {
		return nil, nil, AppConfig{}, nil, fmt.Errorf("development configuration requires a build with -tags=dev: %w", ErrDevelopmentFeatureUnavailable)
	}
	load.Defaults = map[string]any{"app": map[string]any{
		"name": "forge-app", "shutdown_timeout": "15s", "health_timeout": "2s", "health_total_timeout": defaultHealthTotalTimeout,
	}}
	schemas := map[string]any{"app": AppConfig{}}
	for _, e := range ordered {
		if e.spec.Section == "" {
			continue
		}
		schemas[e.spec.Section] = e.spec.Schema
		if e.spec.Defaults != nil {
			load.Defaults[e.spec.Section] = e.spec.Defaults
		}
		load.Env = append(load.Env, e.spec.Env...)
		if e.spec.NamedFiles != nil {
			source := *e.spec.NamedFiles
			source.Section = e.spec.Section
			load.NamedFiles = append(load.NamedFiles, source)
		}
	}
	var missing []builtin
	for _, b := range builtins {
		if _, ok := schemas[b.section]; !ok {
			schemas[b.section] = unavailableConfig{}
			missing = append(missing, b)
			if b.section == "httpclient" {
				load.NamedFiles = append(load.NamedFiles, config.NamedFiles{Section: "httpclient", Directory: "services", Map: "services", Unavailable: true})
			}
		}
	}
	for name, schema := range o.schemas {
		if _, ok := schemas[name]; ok {
			return nil, nil, AppConfig{}, nil, fmt.Errorf("%w: %s", ErrModuleDuplicate, name)
		}
		schemas[name] = schema
	}
	validators := append([]config.Validator(nil), o.validators...)
	validators = append(validators, func(_ context.Context, s *config.Snapshot) error {
		for _, b := range missing {
			if enabled(s, b.section) {
				return &missingAdapter{name: b.name}
			}
		}
		if watch, _ := s.Value("app.config_watch"); watch == true && (!developmentBuild || s.Environment() != config.Development) {
			return ErrDevelopmentFeatureUnavailable
		}
		return nil
	})
	l, err := config.NewLoader(schemas, validators...)
	if err != nil {
		return nil, nil, AppConfig{}, nil, err
	}
	s, err := l.Load(ctx, *load)
	if err != nil {
		// Preserve a readable missing-adapter message (Toolkit intentionally
		// masks arbitrary cross-validator error text).
		if detail := missingDetail(err); detail != nil {
			return nil, nil, AppConfig{}, nil, detail
		}
		var detail *config.Error
		if errors.As(err, &detail) && errors.Is(err, config.ErrUnknownField) {
			section, _, _ := strings.Cut(detail.Path, ".")
			if strings.HasPrefix(section, "redis_") && moduleName.MatchString(section) {
				if _, registered := schemas[section]; !registered {
					return nil, nil, AppConfig{}, nil, fmt.Errorf("%w: %s requires a named Redis module: %w", ErrModuleNotRegistered, section, err)
				}
			}
			for _, b := range missing {
				if strings.HasPrefix(detail.Path, b.section+".") {
					return nil, nil, AppConfig{}, nil, fmt.Errorf("%w: %s (without adapter only enabled=false is allowed): %w", ErrModuleNotRegistered, b.name, err)
				}
			}
		}
		return nil, nil, AppConfig{}, nil, err
	}
	for _, e := range ordered {
		if e.spec.Section != "" {
			e.enabled = enabled(s, e.spec.Section)
		}
	}
	var c AppConfig
	if err := s.Decode("app", &c); err != nil {
		return nil, nil, c, nil, err
	}
	if c.HealthTotalTimeout == "" {
		c.HealthTotalTimeout = defaultHealthTotalTimeout
	}
	store, err := config.NewStore(s)
	sections := make([]string, 0, len(schemas))
	for name := range schemas {
		sections = append(sections, name)
	}
	slices.Sort(sections)
	return l, store, c, sections, err
}

type missingAdapter struct{ name string }

func (e *missingAdapter) Error() string {
	return fmt.Sprintf("module %s is enabled in configuration but is not registered", e.name)
}
func (e *missingAdapter) Unwrap() error { return ErrModuleNotRegistered }
func missingDetail(err error) error {
	var e *missingAdapter
	if errors.As(err, &e) {
		return e
	}
	return nil
}
func enabled(s *config.Snapshot, section string) bool {
	v, _ := s.Value(section + ".enabled")
	b, _ := v.(bool)
	return b
}
