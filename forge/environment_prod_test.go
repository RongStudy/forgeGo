//go:build !dev

package forge_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/toolkit/config"
)

func TestProductionBuildRejectsDevelopmentConfig(t *testing.T) {
	root := t.TempDir()
	developmentDir := filepath.Join(root, string(config.Development))
	if err := os.Mkdir(developmentDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Even a valid development file with config_watch disabled must be rejected.
	if err := os.WriteFile(filepath.Join(developmentDir, "app.toml"), []byte("[app]\nname = 'development-app'\nconfig_watch = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FORGE_ENV", string(config.Development))
	t.Setenv("CUSTOM_FORGE_ENV", string(config.Development))

	for _, tc := range []struct {
		name string
		opts []forge.Option
	}{
		{name: "default environment variable"},
		{name: "custom environment variable", opts: []forge.Option{forge.WithEnvironmentFromEnv("CUSTOM_FORGE_ENV")}},
		{name: "explicit environment", opts: []forge.Option{forge.WithEnvironment(config.Development)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := append([]forge.Option{forge.WithConfigDir(root)}, tc.opts...)
			if _, err := forge.Preflight(t.Context(), nil, opts...); !errors.Is(err, forge.ErrDevelopmentFeatureUnavailable) {
				t.Fatalf("Preflight error = %v, want ErrDevelopmentFeatureUnavailable", err)
			}
		})
	}

	t.Run("missing config root", func(t *testing.T) {
		missingRoot := filepath.Join(root, "missing")
		_, err := forge.Preflight(t.Context(), nil, forge.WithConfigDir(missingRoot), forge.WithEnvironment(config.Development))
		if !errors.Is(err, forge.ErrDevelopmentFeatureUnavailable) {
			t.Fatalf("Preflight with missing config root: error = %v, want ErrDevelopmentFeatureUnavailable", err)
		}
	})

	for _, env := range []config.Environment{config.Test, config.Production} {
		t.Run(string(env), func(t *testing.T) {
			app, err := forge.NewContext(t.Context(), forge.WithConfigDir(root), forge.WithEnvironment(env))
			if err != nil {
				t.Fatal(err)
			}
			if got := app.Config().Environment(); got != env {
				t.Errorf("environment = %q, want %q", got, env)
			}
		})
	}
}
