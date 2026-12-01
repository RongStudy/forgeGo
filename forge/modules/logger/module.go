// Package logger adapts Toolkit logging to an explicitly registered Forge module.
package logger

import (
	"context"
	"log/slog"
	"reflect"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/toolkit/config"
	log "github.com/RongStudy/forgeGo/toolkit/logger"
	"go.uber.org/zap"
)

// Module owns an instance of the Toolkit Logger.
type Module struct {
	log      *log.Logger
	eventLog *log.Logger
	options  []log.Option
}

// New constructs an inactive module; output is opened in Init only.
func New(options ...log.Option) *Module {
	return &Module{options: append([]log.Option(nil), options...)}
}

// Name is the module and resource key.
func (*Module) Name() string { return "logger" }

// DependsOn declares no dependencies.
func (*Module) DependsOn() []string { return nil }

// ConfigSpec declares logger configuration and explicit overrides.
func (*Module) ConfigSpec() forge.ConfigSpec {
	return forge.ConfigSpec{Section: "logger", Schema: log.Config{}, Defaults: log.DefaultConfig(), Env: []config.EnvBinding{{Name: "FORGE_LOGGER_MIN_LEVEL", Key: "logger.min_level"}, {Name: "FORGE_LOGGER_OUTPUT", Key: "logger.output"}, {Name: "FORGE_LOGGER_FILENAME", Key: "logger.file.filename"}}}
}

// Init creates and publishes the configured logger with standard app fields.
func (m *Module) Init(ctx context.Context, a *forge.App) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var c log.Config
	if err := a.Config().Decode("logger", &c); err != nil {
		return err
	}
	l, err := log.New(c, m.options...)
	if err != nil {
		return err
	}
	m.log = l.With(zap.String("service", a.Settings().Name), zap.String("environment", string(a.Config().Environment())))
	// Skip event, App's dispatch, and the public App or Context logging method.
	m.eventLog = m.log.WithCallerSkip(3)
	if err := a.Provide("logger", m.log); err != nil {
		return err
	}
	return a.SetEventLogger(m.event)
}

// Start is a no-op; the logger has no background service.
func (*Module) Start(context.Context) error { return nil }

// Stop fully closes output resources including the synchronous rotating writer.
func (m *Module) Stop(ctx context.Context) error {
	if m.log == nil {
		return nil
	}
	return m.log.CloseContext(ctx)
}

// Get returns the App-owned Toolkit Logger and its native Zap access.
func Get(a *forge.App) (*log.Logger, error) { return forge.Get[*log.Logger](a, "logger") }
func (m *Module) event(ctx context.Context, level slog.Level, message string, attrs ...slog.Attr) {
	var threshold log.Level
	switch {
	case level >= forge.LevelFatal:
		threshold = log.FatalLevel
	case level >= forge.LevelPanic:
		threshold = log.PanicLevel
	case level >= forge.LevelDPanic:
		threshold = log.DPanicLevel
	case level >= slog.LevelError:
		threshold = log.ErrorLevel
	case level >= slog.LevelWarn:
		threshold = log.WarnLevel
	case level >= slog.LevelInfo:
		threshold = log.InfoLevel
	case level >= forge.LevelTrace:
		threshold = log.TraceLevel
	default:
		threshold = log.DebugLevel
	}
	if !m.eventLog.Enabled(threshold) {
		return
	}
	m.eventLog.LogContext(ctx, threshold, message, zapFields(attrs)...)
}

func zapFields(attrs []slog.Attr) []log.Field {
	var fields []log.Field
	for _, attr := range attrs {
		value := attr.Value.Resolve()
		if value.Kind() != slog.KindGroup {
			fields = append(fields, zap.Any(attr.Key, value.Any()))
			continue
		}
		if group := zapFields(value.Group()); attr.Key == "" {
			fields = append(fields, group...)
		} else if len(group) > 0 {
			fields = append(fields, zap.Dict(attr.Key, group...))
		}
	}
	return fields
}

// PrepareReload supports only minimum level changes. Any static change rejects
// the entire reload transaction and leaves the live logger unchanged.
func (m *Module) PrepareReload(ctx context.Context, old, next *config.Snapshot) (config.PreparedChange, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var a, b log.Config
	if err := old.Decode("logger", &a); err != nil {
		return nil, err
	}
	if err := next.Decode("logger", &b); err != nil {
		return nil, err
	}
	level, err := log.ParseLevel(b.MinLevel)
	if err != nil {
		return nil, err
	}
	a.MinLevel = b.MinLevel
	if !reflect.DeepEqual(a, b) {
		return nil, forge.ErrRestartRequired
	}
	return levelChange{m.log, level}, nil
}

type levelChange struct {
	log   *log.Logger
	level log.Level
}

func (c levelChange) Commit() { _ = c.log.SetMinLevel(c.level) }
func (levelChange) Rollback() {}
