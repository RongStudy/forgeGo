package forge

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/config"
)

// State is the observable application lifecycle phase. New performs config
// load, registration and resolution synchronously before returning StateNew.
type State string

const (
	// StateNew indicates resolved configuration with no allocated resources.
	StateNew State = "new"
	// StateInitializing indicates module Init is in progress.
	StateInitializing State = "initializing"
	// StateInitialized indicates all modules initialized and Start is in progress.
	StateInitialized State = "initialized"
	// StateRunning indicates all modules started successfully.
	StateRunning State = "running"
	// StateStopping indicates graceful or rollback cleanup is in progress.
	StateStopping State = "stopping"
	// StateStopped indicates normal cleanup completed.
	StateStopped State = "stopped"
	// StateFailed indicates startup failed and rollback completed.
	StateFailed State = "failed"
)

// App owns an independent module registry, configuration, and lifecycle.
// It is single-use and must not be copied.
type App struct {
	mu                             sync.RWMutex
	op                             chan struct{}
	state                          State
	byName                         map[string]*entry
	ordered                        []*entry
	owned                          []*entry
	resources                      map[string]any
	store                          *config.Store
	loader                         *config.Loader
	load                           config.LoadOptions
	sections                       []string
	settings                       AppConfig
	fallback                       *slog.Logger
	log                            EventLogger
	shutdownTimeout, healthTimeout time.Duration
	healthTotalTimeout             time.Duration
	failure                        chan struct{}
	failErr                        error
	done                           chan struct{}
	run                            context.Context
	cancel                         context.CancelFunc
	reloadCtx                      context.Context
	cancelReload                   context.CancelFunc
	shutdownRequested              bool
	startErr                       error
	stopErr                        error
	dynamic                        map[string]bool
	watchStart                     ConfigWatchStarter
	watch                          io.Closer
}

// New loads configuration and resolves modules without allocating resources.
func New(opts ...Option) (*App, error) { return NewContext(context.Background(), opts...) }

// NewContext is New with explicit cancellation for configuration loading.
func NewContext(ctx context.Context, opts ...Option) (*App, error) {
	o := options{load: config.LoadOptions{BaseDir: "configs"}, envName: "FORGE_ENV"}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	ordered, byName, err := registry(o.modules)
	if err != nil {
		return nil, err
	}
	loader, store, c, sections, err := assembleConfig(ctx, &o, ordered)
	if err != nil {
		return nil, err
	}
	dynamic := make(map[string]bool, len(o.dynamic))
	for _, name := range o.dynamic {
		if _, ok := o.schemas[name]; !ok {
			return nil, fmt.Errorf("%w: dynamic section %s is not a business schema", ErrModuleInvalid, name)
		}
		dynamic[name] = true
	}
	ordered, err = resolve(ordered, byName)
	if err != nil {
		return nil, err
	}
	if o.fallback == nil {
		o.fallback = slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{ReplaceAttr: labelExtraLevels}))
	}
	shutdown, _ := time.ParseDuration(c.ShutdownTimeout)
	health, _ := time.ParseDuration(c.HealthTimeout)
	healthTotal, _ := time.ParseDuration(c.HealthTotalTimeout)
	return &App{op: make(chan struct{}, 1), state: StateNew, byName: byName, ordered: ordered, resources: make(map[string]any), store: store, loader: loader, load: o.load, sections: sections, settings: c, fallback: o.fallback, shutdownTimeout: shutdown, healthTimeout: health, healthTotalTimeout: healthTotal, failure: make(chan struct{}), done: make(chan struct{}), dynamic: dynamic}, nil
}

// Config returns the current immutable configuration.
func (a *App) Config() *config.Snapshot { return a.store.Current() }

// Settings returns the static application settings.
func (a *App) Settings() AppConfig { return a.settings }

// State returns the current lifecycle phase.
func (a *App) State() State { a.mu.RLock(); defer a.mu.RUnlock(); return a.state }

// Done is closed after normal shutdown or rollback completes.
func (a *App) Done() <-chan struct{} { return a.done }
func (a *App) lock(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case a.op <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (a *App) unlock() { <-a.op }
