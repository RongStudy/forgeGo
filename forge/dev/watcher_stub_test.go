//go:build !dev

package dev_test

import (
	"context"
	"errors"
	"testing"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/forge/dev"
	"github.com/RongStudy/forgeGo/toolkit/config"
)

func TestProductionStubs(t *testing.T) {
	a, e := forge.New(forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Production))
	if e != nil {
		t.Fatal(e)
	}
	if e := dev.Enable(a, dev.WatchOptions{Dirs: []string{t.TempDir()}}); !errors.Is(e, dev.ErrDevelopmentFeatureUnavailable) {
		t.Fatal(e)
	}
	if w, e := dev.Watch(context.Background(), dev.WatchOptions{}, func(context.Context) error { t.Error("production callback invoked"); return nil }); w != nil || !errors.Is(e, dev.ErrDevelopmentFeatureUnavailable) {
		t.Fatal(w, e)
	}
	if e := a.ReloadConfig(context.Background()); !errors.Is(e, dev.ErrDevelopmentFeatureUnavailable) {
		t.Fatal(e)
	}
	t.Setenv("FORGE_TEST_MISSING_ENV", "")
	if _, e := forge.New(forge.WithConfigDir(t.TempDir()), forge.WithEnvironmentFromEnv("FORGE_TEST_MISSING_ENV")); !errors.Is(e, config.ErrEnvironment) {
		t.Fatal(e)
	}
}
