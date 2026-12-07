package httpclient

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/toolkit/config"
	hc "github.com/RongStudy/forgeGo/toolkit/httpclient"
)

func writeConfig(t *testing.T, root, name, body string) {
	t.Helper()
	p := filepath.Join(root, name)
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
}

type moduleTransport func(*http.Request) (*http.Response, error)

func (f moduleTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestModuleDiscoversServicesAndAppliesLayerPrecedence(t *testing.T) {
	root := t.TempDir()
	writeConfig(t, root, "base/httpclient.toml", "[httpclient]\nenabled=true\n[httpclient.defaults]\ntimeout='10s'\n[httpclient.headers]\nX-Example=['public']\n[httpclient.retry]\nenabled=true\n")
	writeConfig(t, root, "base/services/payment.toml", "base_url='https://pay.example/v1/'\ntimeout='5s'\ncredential_binding='pay'\n[headers]\n'x-example'=['service']\n[retry]\nstatuses=[]\n")
	writeConfig(t, root, "base/services/ai.toml", "base_url='https://ai.example/'\ntimeout='60s'\n[retry]\nenabled=false\n")
	writeConfig(t, root, "production/httpclient.toml", "[httpclient.defaults]\ntimeout='8s'\n")
	writeConfig(t, root, "production/services/payment.toml", "timeout='4s'\n[headers]\nX-EXAMPLE=[]\n")
	writeConfig(t, root, "development/services/bad.toml", "!!!invalid-in-unselected-env!!!")
	t.Setenv("FORGE_HTTPCLIENT_TIMEOUT", "3s")
	t.Setenv("PAYMENT_TIMEOUT", "2s")
	var hit int
	mod := New(WithCredentialBinding("pay", CredentialBinding{AllowedOrigins: []string{"https://pay.example"}, Authenticator: hc.Bearer(func(context.Context) (string, error) { return "fixture", nil })}),
		WithClientOptions("payment", hc.WithRoundTripper(moduleTransport(func(r *http.Request) (*http.Response, error) {
			hit++
			if r.URL.Path != "/v1/items" || r.Header.Get("X-Example") != "" || r.Header.Get("Authorization") != "Bearer fixture" {
				t.Errorf("unexpected effective request: %s %v", r.URL, r.Header)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok"))}, nil
		}))))
	app, e := forge.New(forge.WithConfigDir(root), forge.WithEnvironment(config.Production), forge.WithModules(mod),
		forge.WithBindings(config.EnvBinding{Name: "PAYMENT_TIMEOUT", Key: "httpclient.services.payment.timeout"}),
		forge.WithOverrides(map[string]any{"httpclient": map[string]any{"services": map[string]any{"payment": map[string]any{"timeout": "1s"}}}}))
	if e != nil {
		t.Fatal(e)
	}
	var cfg moduleConfig
	if e = app.Config().Decode("httpclient", &cfg); e != nil {
		t.Fatal(e)
	}
	if *cfg.Services["payment"].Timeout != "1s" || *cfg.Services["ai"].Timeout != "3s" || *cfg.Services["ai"].Retry.Enabled || cfg.Services["payment"].Retry.Statuses == nil || len(cfg.Services["payment"].Retry.Statuses) != 0 {
		t.Fatalf("unexpected effective config")
	}
	if cfg.Services["ai"].CredentialBinding != nil || app.Config().Source("httpclient.services.payment.headers.X-Example") != filepath.Join(root, "production/services/payment.toml") {
		t.Fatal("identity or source did not isolate")
	}
	if e = app.Start(t.Context()); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = app.Shutdown(ctx)
	})
	reg, e := RegistryFrom(app)
	if e != nil || !reflect.DeepEqual(reg.Names(), []string{"ai", "default", "payment"}) || hit != 0 {
		t.Fatalf("registry/probe: %v %d", e, hit)
	}
	pay, e := Get(app, "payment")
	if e != nil {
		t.Fatal(e)
	}
	req, e := pay.NewRequest(t.Context(), http.MethodGet, "items")
	if e != nil {
		t.Fatal(e)
	}
	if body, _, e := pay.DoText(req); e != nil || hit != 1 || body != "ok" {
		t.Fatalf("payment: %q %d %v", body, hit, e)
	}
	if _, e := Get(app, "unregistered"); !errors.Is(e, hc.ErrClientNotFound) {
		t.Fatal(e)
	}
}

func TestHeaderEnvironmentBindingsRejectCaseAliases(t *testing.T) {
	root := t.TempDir()
	writeConfig(t, root, "base/httpclient.toml", "[httpclient]\nenabled=true")
	writeConfig(t, root, "base/services/payment.toml", "base_url='https://pay.example/'")
	t.Setenv("FORGE_REVIEW_FIRST_HEADER", `["first"]`)
	t.Setenv("FORGE_REVIEW_SECOND_HEADER", `["second"]`)
	for _, prefix := range []string{"httpclient.headers.", "httpclient.services.payment.headers."} {
		t.Run(prefix, func(t *testing.T) {
			_, err := forge.New(forge.WithConfigDir(root), forge.WithEnvironment(config.Test), forge.WithModules(New()),
				forge.WithBindings(config.EnvBinding{Name: "FORGE_REVIEW_FIRST_HEADER", Key: prefix + "X-Demo"},
					config.EnvBinding{Name: "FORGE_REVIEW_SECOND_HEADER", Key: prefix + "x-demo"}))
			if !errors.Is(err, config.ErrSchema) {
				t.Fatalf("duplicate logical header binding: %v", err)
			}
		})
	}
	app, err := forge.New(forge.WithConfigDir(root), forge.WithEnvironment(config.Test), forge.WithModules(New()),
		forge.WithBindings(config.EnvBinding{Name: "FORGE_REVIEW_FIRST_HEADER", Key: "httpclient.headers.X-Demo"},
			config.EnvBinding{Name: "FORGE_REVIEW_SECOND_HEADER", Key: "httpclient.services.payment.headers.x-demo"}))
	if err != nil {
		t.Fatal(err)
	}
	v, ok := app.Config().Value("httpclient.services.payment.headers.X-Demo")
	if !ok || !reflect.DeepEqual(v, []any{"second"}) {
		t.Fatalf("service binding did not override the public header: %#v", v)
	}
}

func TestDeprecatedLoggingKeysAreAccepted(t *testing.T) {
	root := t.TempDir()
	writeConfig(t, root, "base/httpclient.toml", `
[httpclient]
enabled = true
[httpclient.logging]
enabled = true
redact_headers = ["X-Other"]
redact_query = ["other"]
`)
	writeConfig(t, root, "base/services/catalog.toml", `
base_url = "https://catalog.example/"
[logging]
redact_headers = []
redact_query = []
`)
	mod := New(WithClientOptions("catalog", hc.WithRoundTripper(moduleTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("X-Internal") != "fixture-header" || r.URL.Query().Get("private") != "fixture-query" {
			t.Error("test input did not reach the transport")
		}
		return &http.Response{StatusCode: http.StatusNoContent, Header: http.Header{"X-Internal": {"fixture-response"}}}, nil
	}))))
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	app, err := forge.New(forge.WithConfigDir(root), forge.WithEnvironment(config.Test), forge.WithModules(mod), forge.WithFallbackLogger(logger))
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Shutdown(context.Background()) })
	catalog, err := Get(app, "catalog")
	if err != nil {
		t.Fatal(err)
	}
	req, err := catalog.NewRequest(t.Context(), http.MethodGet, "items?private=fixture-query", hc.WithHeaders(http.Header{"X-Internal": {"fixture-header"}}))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := catalog.DoText(req); err != nil {
		t.Fatal(err)
	}
	if output := logs.String(); !strings.Contains(output, "outbound HTTP call_done") || strings.Contains(output, "fixture-") {
		t.Fatalf("unexpected HTTP log output: %s", output)
	}
}

func TestModuleRejectsConfigAndDoesNotPublishPartialRegistry(t *testing.T) {
	for _, item := range []struct {
		path, body string
		want       error
	}{
		{"base/services/Invalid.toml", "", config.ErrSource},
		{"base/services/ai.TOML", "", config.ErrSource},
		{"base/services/payment.toml", "base_url='https://pay.example/'\nsecret_value='do-not-log'", config.ErrUnknownField},
		{"base/services/payment.toml", "base_url='https://pay.example/'\ntimeout='do-not-log'", config.ErrValidation},
		{"base/services/default.toml", "", config.ErrSource},
		{"base/httpclient.toml", "[httpclient]\nenabled=true\n[httpclient.services.pay]\nbase_url='https://pay.example/'", config.ErrUnknownField},
	} {
		t.Run(item.path, func(t *testing.T) {
			root := t.TempDir()
			writeConfig(t, root, "base/httpclient.toml", "[httpclient]\nenabled=true")
			writeConfig(t, root, item.path, item.body)
			_, e := forge.New(forge.WithConfigDir(root), forge.WithEnvironment(config.Test), forge.WithModules(New()))
			if !errors.Is(e, item.want) || strings.Contains(e.Error(), "do-not-log") {
				t.Fatalf("want %v safely, got %v", item.want, e)
			}
		})
	}
	root := t.TempDir()
	writeConfig(t, root, "base/httpclient.toml", "[httpclient]\nenabled=true")
	writeConfig(t, root, "base/services/aa.toml", "base_url='https://aa.example/'")
	writeConfig(t, root, "base/services/zz.toml", "base_url='https://zz.example/'\ncredential_binding='missing'")
	if _, e := forge.New(forge.WithConfigDir(root), forge.WithEnvironment(config.Test)); !errors.Is(e, forge.ErrModuleNotRegistered) {
		t.Fatalf("missing module: %v", e)
	}
	app, e := forge.New(forge.WithConfigDir(root), forge.WithEnvironment(config.Test), forge.WithModules(New()))
	if e != nil {
		t.Fatal(e)
	}
	_, preflightErr := forge.Preflight(t.Context(), nil, forge.WithConfigDir(root), forge.WithEnvironment(config.Test), forge.WithModules(New()))
	var detail *config.Error
	if !errors.As(preflightErr, &detail) || !errors.Is(detail.Kind, config.ErrValidation) || detail.Path != "httpclient.services.zz.credential_binding" || detail.Source != filepath.Join(root, "base/services/zz.toml") {
		t.Fatalf("expected source-aware preflight error, got %v", preflightErr)
	}
	if e = app.Start(t.Context()); e == nil || !strings.Contains(e.Error(), "zz.toml") || !strings.Contains(e.Error(), "credential_binding") {
		t.Fatalf("missing binding: %v", e)
	}
	if _, e := RegistryFrom(app); !errors.Is(e, forge.ErrResourceUnavailable) {
		t.Fatalf("published partial registry: %v", e)
	}
}

type recordingClientModule struct {
	*Module
	created []*hc.Client
}

func (m *recordingClientModule) Init(ctx context.Context, app *forge.App) error {
	return m.initClients(ctx, app, func(cfg hc.Config, opts ...hc.Option) (*hc.Client, error) {
		client, err := hc.New(cfg, opts...)
		if err == nil {
			m.created = append(m.created, client)
		}
		return client, err
	})
}

func TestModuleClosesPreviouslyCreatedClientsOnConstructionFailure(t *testing.T) {
	root := t.TempDir()
	writeConfig(t, root, "base/httpclient.toml", "[httpclient]\nenabled=true")
	writeConfig(t, root, "base/services/aa.toml", "base_url='https://aa.example/'")
	writeConfig(t, root, "base/services/zz.toml", "base_url='https://zz.example/'")
	// ValidateConfig accepts the middleware. Its constructor runs only in hc.New.
	mod := &recordingClientModule{Module: New(WithClientOptions("zz", hc.WithAttemptMiddleware(func(hc.AttemptFunc) hc.AttemptFunc {
		return nil
	})))}
	app, err := forge.New(forge.WithConfigDir(root), forge.WithEnvironment(config.Test), forge.WithModules(mod))
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "middleware result") {
		t.Fatalf("expected client construction failure, got %v", err)
	}
	if len(mod.created) != 2 {
		t.Fatalf("created clients = %d, want default and aa", len(mod.created))
	}
	for i, client := range mod.created {
		if _, err := client.RoundTripper(); !errors.Is(err, hc.ErrClientClosed) {
			t.Errorf("client %d remains usable: %v", i, err)
		}
	}
	if _, err := RegistryFrom(app); mod.registry != nil || !errors.Is(err, forge.ErrResourceUnavailable) {
		t.Fatalf("unexpected registry after rollback: %v", err)
	}
}

func TestPreflightRejectsPublicHTTPConfigDirectory(t *testing.T) {
	for _, layer := range []string{"base", "test"} {
		t.Run(layer, func(t *testing.T) {
			root := t.TempDir()
			opts := []forge.Option{forge.WithConfigDir(root), forge.WithEnvironment(config.Test), forge.WithModules(New())}
			if _, err := forge.Preflight(t.Context(), nil, opts...); err != nil {
				t.Fatalf("missing optional HTTP file: %v", err)
			}
			dir := filepath.Join(root, layer, "httpclient.toml")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			_, err := forge.Preflight(t.Context(), nil, opts...)
			if !errors.Is(err, config.ErrSource) || !strings.Contains(err.Error(), dir) {
				t.Fatalf("expected a source error for %s, got %v", dir, err)
			}
		})
	}
}

func TestPreflightValidatesHTTPBindingWithoutLoadingCredentials(t *testing.T) {
	root := t.TempDir()
	writeConfig(t, root, "base/httpclient.toml", "[httpclient]\nenabled=true")
	writeConfig(t, root, "base/services/catalog.toml", "base_url='https://catalog.example/'\ncredential_binding='catalog'")
	mod := New(WithCredentialBinding("catalog", CredentialBinding{
		AllowedOrigins: []string{"https://catalog.example"},
		Authenticator: hc.Bearer(func(context.Context) (string, error) {
			t.Fatal("preflight resolved credentials")
			return "", nil
		}),
	}), WithClientOptions("catalog", hc.WithRoundTripper(moduleTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("preflight sent a request")
		return nil, nil
	}))))
	if _, err := forge.Preflight(t.Context(), nil, forge.WithConfigDir(root), forge.WithEnvironment(config.Test), forge.WithModules(mod)); err != nil || mod.registry != nil {
		t.Fatalf("preflight did not remain offline: %v", err)
	}
	if _, err := forge.Preflight(t.Context(), nil, forge.WithConfigDir(root), forge.WithEnvironment(config.Test), forge.WithModules(New()),
		forge.WithOverrides(map[string]any{"httpclient": map[string]any{"enabled": false}})); err != nil {
		t.Fatalf("preflight checked the disabled adapter's bindings: %v", err)
	}
}
