package forge_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/toolkit/config"
)

type offlineModule struct{ t *testing.T }

func (offlineModule) Name() string        { return "offline" }
func (offlineModule) DependsOn() []string { return nil }
func (m offlineModule) Init(context.Context, *forge.App) error {
	m.t.Fatal("preflight ran Init")
	return nil
}
func (m offlineModule) Start(context.Context) error { m.t.Fatal("preflight ran Start"); return nil }
func (m offlineModule) Stop(context.Context) error  { m.t.Fatal("preflight ran Stop"); return nil }

func TestPreflightReportsSourcesWithoutStartingModules(t *testing.T) {
	t.Setenv("PREFLIGHT_TEST_NAME", "hidden-app-name")
	keys := []string{"app.name", "app.shutdown_timeout", "app.unknown"}
	report, err := forge.Preflight(t.Context(), keys, forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Test),
		forge.WithBindings(config.EnvBinding{Name: "PREFLIGHT_TEST_NAME", Key: "app.name"}), forge.WithModules(offlineModule{t}))
	if err != nil {
		t.Fatal(err)
	}
	want := []forge.ConfigKeySource{
		{Key: "app.name", Present: true, Source: "env:PREFLIGHT_TEST_NAME"},
		{Key: "app.shutdown_timeout", Present: true, Source: "defaults"},
		{Key: "app.unknown"},
	}
	if report.Environment != config.Test || !reflect.DeepEqual(report.Keys, want) || len(report.Modules) != 1 || !report.Modules[0].Enabled || !reflect.DeepEqual(report.StartOrder, []string{"offline"}) {
		t.Fatalf("unexpected preflight report: %+v", report)
	}
	encoded, err := json.Marshal(report)
	if err != nil || strings.Contains(string(encoded), "hidden-app-name") {
		t.Fatal("preflight exposed a configuration value", err)
	}
	_, err = forge.Preflight(t.Context(), nil, forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Test),
		forge.WithOverrides(map[string]any{"app": map[string]any{"health_total_timeout": "0s"}}))
	if !errors.Is(err, config.ErrValidation) {
		t.Fatalf("preflight accepted invalid configuration: %v", err)
	}
}
