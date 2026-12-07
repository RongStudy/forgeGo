package gin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/toolkit/config"
	native "github.com/gin-gonic/gin"
)

// Routes configures an engine during Init, after optional app dependencies.
type Routes func(*forge.App, *native.Engine) error

// ShutdownHook signals/closes application-owned upgraded or hijacked connections.
// It must honor the shutdown context; net/http does not track those connections.
type ShutdownHook func(context.Context) error

// MiddlewareFactory allows replacement/reordering of built-in middleware.
type MiddlewareFactory func(*forge.App, Config) []native.HandlerFunc

// Option configures a new Gin module without starting it.
type Option func(*Module)

// WithRoutes adds a business route callback.
func WithRoutes(routes Routes) Option { return func(m *Module) { m.routes = append(m.routes, routes) } }

// Handler adapts a handler that receives both the Forge request Context and
// the native Gin context. Middleware can attach values before it runs.
func Handler(app *forge.App, handle func(forge.Context, *native.Context)) native.HandlerFunc {
	return func(c *native.Context) {
		ctx := app.Context(c.Request.Context())
		c.Request = c.Request.WithContext(ctx)
		handle(ctx, c)
	}
}

// WithDependencies declares required module names for route dependencies.
// They initialize before Gin and stop after HTTP has drained.
func WithDependencies(names ...string) Option {
	deps := append([]string(nil), names...)
	return func(m *Module) { m.dependencies = append(m.dependencies, deps...) }
}

// WithoutListener lets a caller serve the App's HTTPHandler in process or
// through its own HTTP server. The caller must finish draining requests and
// cleaning up hijacked connections before shutting down the App. The module
// does not run WithShutdownHook callbacks in this mode.
func WithoutListener() Option { return func(m *Module) { m.withoutListener = true } }

// WithMiddleware replaces the default chain; nil restores the default.
// The request Context is bound to the App before either chain runs.
func WithMiddleware(chain MiddlewareFactory) Option { return func(m *Module) { m.middle = chain } }

// WithShutdownHook adds a hook for hijacked connections in registration order.
// Hooks run only when the module shuts down its own listener.
func WithShutdownHook(hook ShutdownHook) Option {
	return func(m *Module) { m.hooks = append(m.hooks, hook) }
}

// Module owns a Gin engine and, by default, its listener and HTTP Serve goroutine.
type Module struct {
	cfg             Config
	app             *forge.App
	server          *http.Server
	listener        net.Listener
	done            chan struct{}
	requestsMu      sync.Mutex
	activeRequests  int
	requestsDrained chan struct{}
	alive           atomic.Bool
	address         atomic.Value
	routes          []Routes
	hooks           []ShutdownHook
	middle          MiddlewareFactory
	dependencies    []string
	withoutListener bool
}

// New configures an inactive Gin server.
func New(opts ...Option) *Module {
	m := &Module{}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	return m
}

// Name is the gin module and resource key.
func (*Module) Name() string { return "gin" }

// DependsOn returns the hard dependencies declared with WithDependencies.
func (m *Module) DependsOn() []string { return append([]string(nil), m.dependencies...) }

// OptionalDependsOn starts ingress after installed logger and pools and drains it first.
func (*Module) OptionalDependsOn() []string {
	return []string{"logger", "database", "redis", "httpclient"}
}

// ConfigSpec declares the server section and explicit listen address override.
func (*Module) ConfigSpec() forge.ConfigSpec {
	return forge.ConfigSpec{Section: "server", Schema: Config{}, Defaults: DefaultConfig(), Env: []config.EnvBinding{{Name: "FORGE_SERVER_ADDR", Key: "server.addr"}}}
}

// Preflight checks the configured mode against Gin's process-wide setting.
func (*Module) Preflight(ctx context.Context, a *forge.App) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	snapshot := a.Config()
	var cfg Config
	if err := snapshot.Decode("server", &cfg); err != nil {
		return err
	}
	return checkMode(snapshot, cfg.Mode)
}

func checkMode(snapshot *config.Snapshot, mode string) error {
	if mode == "" || native.Mode() == mode {
		return nil
	}
	return fmt.Errorf("server.mode must match Gin process mode; set GIN_MODE before startup: %w",
		&config.Error{Kind: config.ErrValidation, Path: "server.mode", Source: snapshot.Source("server.mode")})
}

// Init builds middleware/routes and prepares an http.Server without listening.
func (m *Module) Init(ctx context.Context, a *forge.App) (result error) {
	// Gin panics on invalid/duplicate route registration. Convert third-party
	// programming errors into a startup error without echoing unsafe values.
	defer func() {
		if recover() != nil {
			result = errors.New("gin route or middleware setup failed")
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	m.app = a
	snapshot := a.Config()
	if err := snapshot.Decode("server", &m.cfg); err != nil {
		return err
	}
	if err := checkMode(snapshot, m.cfg.Mode); err != nil {
		return err
	}
	e := native.New()
	// Gin's automatic redirects run before middleware and honor forwarded
	// prefixes without checking trusted proxies. Keep unmatched paths in the
	// regular middleware chain unless a business route explicitly redirects.
	e.RedirectTrailingSlash = false
	if err := e.SetTrustedProxies(m.cfg.TrustedProxies); err != nil {
		return errors.New("invalid trusted proxy configuration")
	}
	e.ForwardedByClientIP = len(m.cfg.TrustedProxies) > 0
	chain := m.middle
	if chain == nil {
		chain = DefaultMiddleware
	}
	e.Use(chain(a, m.cfg)...)
	if m.cfg.LivePath != "" {
		e.GET(m.cfg.LivePath, func(c *native.Context) {
			if !a.Live() {
				c.JSON(http.StatusServiceUnavailable, native.H{"live": false})
				return
			}
			c.JSON(http.StatusOK, native.H{"live": true})
		})
	}
	if m.cfg.ReadyPath != "" {
		e.GET(m.cfg.ReadyPath, func(c *native.Context) {
			report := a.Readiness(c.Request.Context())
			status := http.StatusOK
			if !report.Ready {
				status = http.StatusServiceUnavailable
			}
			c.JSON(status, report)
		})
	}
	for _, register := range m.routes {
		if register == nil {
			return errors.New("nil route callback")
		}
		if err := register(a, e); err != nil {
			return fmt.Errorf("register Gin routes: %w", err)
		}
	}
	dur := func(s string) time.Duration { d, _ := time.ParseDuration(s); return d }
	handler := bindRequestContext(a, e.Handler())
	m.server = &http.Server{Addr: m.cfg.Addr, Handler: m.trackRequests(handler), ReadHeaderTimeout: dur(m.cfg.ReadHeaderTimeout), ReadTimeout: dur(m.cfg.ReadTimeout), WriteTimeout: dur(m.cfg.WriteTimeout), IdleTimeout: dur(m.cfg.IdleTimeout), MaxHeaderBytes: m.cfg.MaxHeaderBytes, BaseContext: func(net.Listener) context.Context { return ctx }}
	return a.Provide("gin", e)
}

// Start binds synchronously so listen failure rolls back earlier modules.
func (m *Module) Start(ctx context.Context) error {
	if m.withoutListener {
		m.alive.Store(true)
		return nil
	}
	l, err := (&net.ListenConfig{}).Listen(ctx, m.cfg.Network, m.cfg.Addr)
	if err != nil {
		return fmt.Errorf("bind HTTP listener: %w", err)
	}
	m.listener = l
	m.done = make(chan struct{})
	m.address.Store(l.Addr().String())
	m.alive.Store(true)
	go func() {
		defer close(m.done)
		err := m.server.Serve(l)
		m.alive.Store(false)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.app.Fail("gin", err)
		}
	}()
	return nil
}

// Started logs the bound address after Forge releases its lifecycle lock, so a
// blocked log sink cannot stall startup rollback or Shutdown.
func (m *Module) Started(ctx context.Context) {
	if !m.withoutListener {
		m.app.Log(ctx, slog.LevelInfo, "HTTP listener started", slog.String("addr", m.Address()))
	}
}

// Stop drains HTTP requests, forces Close on the HTTP deadline, and waits for
// admitted handlers within the remaining App shutdown budget.
func (m *Module) Stop(ctx context.Context) error {
	if m.listener == nil {
		m.alive.Store(false)
		return nil
	}
	m.requestsMu.Lock()
	m.requestsDrained = make(chan struct{})
	drained := m.requestsDrained
	if m.activeRequests == 0 {
		close(drained)
	}
	m.requestsMu.Unlock()
	d, _ := time.ParseDuration(m.cfg.ShutdownTimeout)
	grace, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	var hooksDone chan error
	if len(m.hooks) != 0 {
		hooksDone = make(chan error, 1)
		// net/http calls this once listeners stop accepting, before it waits
		// for ordinary HTTP requests. Upgraded connections drain in parallel.
		m.server.RegisterOnShutdown(func() {
			var err error
			for _, hook := range m.hooks {
				if hook != nil {
					err = errors.Join(err, hook(grace))
				}
			}
			hooksDone <- err
		})
	}
	err := m.server.Shutdown(grace)
	if err != nil {
		err = errors.Join(err, m.server.Close())
	}
	// If Stop wins the race with the Serve goroutine starting, Shutdown may
	// not know about its listener yet; closing it explicitly is always safe.
	if e := m.listener.Close(); e != nil && !errors.Is(e, net.ErrClosed) {
		err = errors.Join(err, e)
	}
	<-m.done
	m.listener = nil
	if hooksDone != nil {
		select {
		case hookErr := <-hooksDone:
			err = errors.Join(err, hookErr)
		case <-ctx.Done():
			err = errors.Join(err, fmt.Errorf("wait for HTTP shutdown hooks: %w", ctx.Err()))
		}
	}
	select {
	case <-drained:
	default:
		select {
		case <-drained:
		case <-ctx.Done():
			err = errors.Join(err, fmt.Errorf("wait for HTTP handlers: %w", ctx.Err()))
		}
	}
	return err
}

func (m *Module) trackRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.requestsMu.Lock()
		if m.requestsDrained != nil {
			m.requestsMu.Unlock()
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		m.activeRequests++
		m.requestsMu.Unlock()
		defer func() {
			m.requestsMu.Lock()
			m.activeRequests--
			if m.activeRequests == 0 && m.requestsDrained != nil {
				close(m.requestsDrained)
			}
			m.requestsMu.Unlock()
		}()
		next.ServeHTTP(w, r)
	})
}

// Address returns the actual listening address after a successful Start.
func (m *Module) Address() string { addr, _ := m.address.Load().(string); return addr }

// Check reports listener readiness without network I/O.
func (m *Module) Check(context.Context) error {
	if !m.alive.Load() {
		return forge.ErrResourceUnavailable
	}
	return nil
}

// HealthRequired marks ingress as necessary for web app readiness.
func (*Module) HealthRequired() bool { return true }

// Get returns the native Gin Engine owned by the App. Register routes only
// during WithRoutes; adding routes to a serving engine is not thread-safe.
// Use HTTPHandler to bind the App to each request when serving it yourself.
func Get(a *forge.App) (*native.Engine, error) { return forge.Get[*native.Engine](a, "gin") }

// HTTPHandler returns the App's Gin handler with request Context binding.
func HTTPHandler(a *forge.App) (http.Handler, error) {
	engine, err := Get(a)
	if err != nil {
		return nil, err
	}
	return bindRequestContext(a, engine.Handler()), nil
}

func bindRequestContext(a *forge.App, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(a.Context(r.Context())))
	})
}
