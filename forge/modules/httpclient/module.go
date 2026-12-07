// Package httpclient assembles Toolkit clients from Forge's layer configuration.
package httpclient

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/toolkit/config"
	client "github.com/RongStudy/forgeGo/toolkit/httpclient"
)

// CredentialBinding is an application-owned identity with an explicit origin scope.
type CredentialBinding struct {
	AllowedOrigins []string
	Authenticator  client.Authenticator
	Signer         client.Signer
}

// ModuleOption configures one adapter before it is registered.
type ModuleOption struct{ apply func(*Module) error }

// Module owns the registry and the clients it publishes to one App.
type Module struct {
	bindings      map[string]CredentialBinding
	clientOptions map[string][]client.Option
	optionErr     error
	registry      *client.Registry
}

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

// New prepares a module without reading files, resolving credentials or dialing.
func New(opts ...ModuleOption) *Module {
	m := &Module{bindings: map[string]CredentialBinding{}, clientOptions: map[string][]client.Option{}}
	for _, o := range opts {
		if o.apply == nil {
			m.optionErr = field("options", "invalid module option")
			break
		}
		if err := o.apply(m); err != nil {
			m.optionErr = err
			break
		}
	}
	return m
}

// WithClientOptions supplies options for an already discovered service or default.
func WithClientOptions(name string, opts ...client.Option) ModuleOption {
	opts = slices.Clone(opts)
	return ModuleOption{func(m *Module) error {
		if !namePattern.MatchString(name) {
			return field("options", "invalid client name")
		}
		if _, ok := m.clientOptions[name]; ok {
			return field("options", "duplicate client options")
		}
		m.clientOptions[name] = opts
		return nil
	}}
}

// WithCredentialBinding registers a non-secret binding name used in service TOML.
func WithCredentialBinding(name string, binding CredentialBinding) ModuleOption {
	binding.AllowedOrigins = slices.Clone(binding.AllowedOrigins)
	return ModuleOption{func(m *Module) error {
		if !namePattern.MatchString(name) || len(binding.AllowedOrigins) == 0 || binding.Authenticator == nil && binding.Signer == nil {
			return field("credential_binding", "invalid credential binding")
		}
		if _, ok := m.bindings[name]; ok {
			return field("credential_binding", "duplicate credential binding")
		}
		m.bindings[name] = binding
		return nil
	}}
}

func (m *Module) Name() string                { return "httpclient" }
func (m *Module) DependsOn() []string         { return nil }
func (m *Module) OptionalDependsOn() []string { return []string{"logger"} }

// ConfigSpec defines the public section and its named files within each Forge layer.
func (m *Module) ConfigSpec() forge.ConfigSpec {
	return forge.ConfigSpec{Section: "httpclient", Schema: moduleConfig{}, Defaults: map[string]any{"enabled": false},
		Env:        []config.EnvBinding{{Name: "FORGE_HTTPCLIENT_TIMEOUT", Key: "httpclient.defaults.timeout"}},
		NamedFiles: &config.NamedFiles{Directory: "services", Map: "services", Flatten: "defaults", Header: "headers", Inherit: []string{"headers", "transport", "limits", "retry", "redirect", "target", "logging"}},
	}
}

func serviceNames[T any](m map[string]T) []string { return slices.Sorted(maps.Keys(m)) }

type clientPlan struct {
	name string
	cfg  client.Config
	opts []client.Option
}

func (m *Module) plan(app *forge.App, snap *config.Snapshot, name string, s serviceConfig, loadMaterial bool) (clientPlan, error) {
	named := name != "default"
	prefix := "httpclient"
	if named {
		prefix += ".services." + name
	}
	bad := func(path string) error {
		path = strings.TrimSuffix(prefix+"."+path, ".")
		return &config.Error{Source: snap.Source(path), Path: path, Kind: config.ErrValidation}
	}
	c, e := s.effective(named)
	if e != nil {
		if f, ok := errors.AsType[*config.FieldError](e); ok {
			return clientPlan{}, bad(f.Field)
		}
		return clientPlan{}, bad("")
	}
	opts := slices.Clone(m.clientOptions[name])
	if name := deref(s.CredentialBinding); name != "" {
		b, ok := m.bindings[name]
		if !ok {
			return clientPlan{}, bad("credential_binding")
		}
		opts = append(opts, client.WithCredentialOrigins(b.AllowedOrigins...))
		if b.Authenticator != nil {
			opts = append(opts, client.WithAuthenticator(b.Authenticator))
		}
		if b.Signer != nil {
			opts = append(opts, client.WithSigner(b.Signer))
		}
	}
	if c.Logging.Enabled {
		opts = append(opts, client.WithLogFunc(app.Log))
	}
	files := s.Transport.TLS
	if files.Cert != nil || files.Key != nil {
		if files.Cert == nil || files.Key == nil || !sameConfigLayer(snap.Source(prefix+".transport.tls.client_cert_file"), snap.Source(prefix+".transport.tls.client_key_file")) {
			return clientPlan{}, bad("transport.tls.client_cert_file")
		}
	}
	if err := client.ValidateConfig(c, opts...); err != nil {
		if f, ok := errors.AsType[*config.FieldError](validationField(err, !named)); ok {
			return clientPlan{}, bad(f.Field)
		}
		return clientPlan{}, bad("")
	}
	if !loadMaterial {
		return clientPlan{name, c, opts}, nil
	}
	if root := deref(files.RootCAFile); root != "" {
		pem, err := readMaterial(root)
		if err != nil {
			return clientPlan{}, bad("transport.tls.root_ca_file")
		}
		c.Transport.TLS.RootCAs, err = trustedRoots(pem)
		if err != nil {
			return clientPlan{}, bad("transport.tls.root_ca_file")
		}
	}
	if cert := deref(files.Cert); cert != "" {
		p, err := readMaterial(cert)
		if err != nil {
			return clientPlan{}, bad("transport.tls.client_cert_file")
		}
		k, err := readMaterial(deref(files.Key))
		if err != nil {
			return clientPlan{}, bad("transport.tls.client_key_file")
		}
		pair, err := tls.X509KeyPair(p, k)
		clear(k)
		if err != nil {
			return clientPlan{}, bad("transport.tls.client_cert_file")
		}
		c.Transport.TLS.Certificates = []tls.Certificate{pair}
	}
	if err := client.ValidateConfig(c, opts...); err != nil {
		return clientPlan{}, bad("transport")
	}
	return clientPlan{name, c, opts}, nil
}

func sameConfigLayer(a, b string) bool {
	return a == b || strings.HasPrefix(a, "env:") && strings.HasPrefix(b, "env:")
}

func readMaterial(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("invalid certificate file type")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	const limit = 1 << 20
	p, readErr := io.ReadAll(io.LimitReader(f, limit+1))
	closeErr := f.Close()
	if len(p) > limit {
		return nil, errors.Join(errors.New("certificate file exceeds size limit"), readErr, closeErr)
	}
	return p, errors.Join(readErr, closeErr)
}

// Preflight validates enabled client plans and their credential bindings
// without opening certificate files, resolving credentials or creating clients.
func (m *Module) Preflight(ctx context.Context, app *forge.App) error {
	_, err := m.plans(ctx, app, false)
	return err
}

func (m *Module) plans(ctx context.Context, app *forge.App, loadMaterial bool) ([]clientPlan, error) {
	if m.optionErr != nil {
		return nil, m.optionErr
	}
	snap := app.Config()
	var cfg moduleConfig
	if err := snap.Decode("httpclient", &cfg); err != nil {
		return nil, err
	}
	for _, name := range serviceNames(m.clientOptions) {
		if _, ok := cfg.Services[name]; !ok && name != "default" {
			return nil, field("options", "client options reference an unknown service")
		}
	}
	plans := make([]clientPlan, 0, len(cfg.Services)+1)
	for _, name := range append([]string{"default"}, serviceNames(cfg.Services)...) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s := cfg.Services[name]
		if name == "default" {
			s = cfg.defaults()
		}
		p, err := m.plan(app, snap, name, s, loadMaterial)
		if err != nil {
			return nil, err
		}
		plans = append(plans, p)
	}
	return plans, nil
}

// Init prepares every effective service and publishes exactly one registry.
func (m *Module) Init(ctx context.Context, app *forge.App) error {
	return m.initClients(ctx, app, client.New)
}

func (m *Module) initClients(ctx context.Context, app *forge.App, newClient func(client.Config, ...client.Option) (*client.Client, error)) (err error) {
	plans, err := m.plans(ctx, app, true)
	if err != nil {
		return err
	}
	created := make([]*client.Client, 0, len(plans))
	named := make(map[string]*client.Client, len(plans)-1)
	defer func() {
		if err != nil {
			stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			if m.registry != nil {
				err = errors.Join(err, m.registry.Shutdown(stop))
				m.registry = nil
			} else {
				for _, c := range created {
					err = errors.Join(err, c.Shutdown(stop))
				}
			}
		}
	}()
	for _, p := range plans {
		if err := ctx.Err(); err != nil {
			return err
		}
		c, e := newClient(p.cfg, p.opts...)
		if e != nil {
			return errors.Join(field("client", "could not create configured client"), e)
		}
		created = append(created, c)
		if p.name != "default" {
			named[p.name] = c
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.registry, err = client.NewRegistry(created[0], named)
	if err != nil {
		return err
	}
	return app.Provide(m.Name(), m.registry)
}

// Start deliberately does not probe downstreams.
func (m *Module) Start(context.Context) error { return nil }

func (m *Module) Stop(ctx context.Context) error {
	if m.registry == nil {
		return nil
	}
	return m.registry.Shutdown(ctx)
}

// RegistryFrom retrieves the App-owned registry.
func RegistryFrom(app *forge.App) (*client.Registry, error) {
	return forge.Get[*client.Registry](app, "httpclient")
}

// Get retrieves one exact name from the App-owned registry.
func Get(app *forge.App, name string) (*client.Client, error) {
	r, err := RegistryFrom(app)
	if err != nil {
		return nil, err
	}
	return r.Get(name)
}
