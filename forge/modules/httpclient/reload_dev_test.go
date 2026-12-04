//go:build dev

package httpclient

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/forge/dev"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
	"github.com/RongStudy/forgeGo/toolkit/config"
)

func TestNamedConfigWatcherRequiresRestartForNewDirectory(t *testing.T) {
	root := t.TempDir()
	writeConfig(t, root, "base/app.toml", "[app]\nconfig_watch = true")
	writeConfig(t, root, "base/httpclient.toml", "[httpclient]\nenabled=true")
	a, e := forge.New(forge.WithConfigDir(root), forge.WithEnvironment(config.Development), forge.WithModules(New()))
	if e != nil {
		t.Fatal(e)
	}
	errC := make(chan error, 10)
	if e = dev.Enable(a, dev.WatchOptions{Debounce: 20 * time.Millisecond, OnError: func(err error) {
		select {
		case errC <- err:
		default:
		}
	}}); e != nil {
		t.Fatal(e)
	}
	if e = a.Start(t.Context()); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		ctx, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		_ = a.Shutdown(ctx)
	})
	old := a.Config().Version()
	writeConfig(t, root, "development/services/first.toml", "base_url='https://first.example/'")
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
	for {
		select {
		case err := <-errC:
			if errors.Is(err, forge.ErrRestartRequired) {
				if a.Config().Version() != old {
					t.Fatal("HTTP config applied live")
				}
				r, e := RegistryFrom(a)
				if e != nil || len(r.Names()) != 1 {
					t.Fatalf("registry changed: %v", e)
				}
				return
			}
			t.Log(err)
		case <-timer.C:
			t.Fatal("watcher missed first service in a new environment directory")
		}
	}
}

func TestInvalidPublicConfigRetainsRestartRequired(t *testing.T) {
	for _, tt := range []struct {
		name, file, body string
		wantRestart      bool
	}{
		{"wrong section in HTTP source", "base/httpclient.toml", "[logger]\nenabled=true", true},
		{"wrong section in app source", "base/app.toml", "[logger]\nenabled=true", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeConfig(t, root, "base/httpclient.toml", "[httpclient]\nenabled=true")
			a, err := forge.New(forge.WithConfigDir(root), forge.WithEnvironment(config.Development), forge.WithModules(New()))
			if err != nil {
				t.Fatal(err)
			}
			if err := a.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
			old := a.Config().Version()
			registry, err := RegistryFrom(a)
			if err != nil {
				t.Fatal(err)
			}
			writeConfig(t, root, tt.file, tt.body)
			err = a.ReloadConfig(t.Context())
			if !errors.Is(err, config.ErrUnknownField) || errors.Is(err, forge.ErrRestartRequired) != tt.wantRestart {
				t.Fatalf("reload error = %v, want restart required = %v", err, tt.wantRestart)
			}
			if got, err := RegistryFrom(a); err != nil || got != registry || a.Config().Version() != old {
				t.Fatalf("reload changed the registry or snapshot: %v", err)
			}
		})
	}
}

func TestPublicHTTPConfigDirectoryDoesNotReplaceSnapshot(t *testing.T) {
	root := t.TempDir()
	writeConfig(t, root, "base/httpclient.toml", "[httpclient]\nenabled=true")
	a, err := forge.New(forge.WithConfigDir(root), forge.WithEnvironment(config.Development), forge.WithModules(New()))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	version := a.Config().Version()
	registry, err := RegistryFrom(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "development", "httpclient.toml"), 0700); err != nil {
		t.Fatal(err)
	}
	err = a.ReloadConfig(t.Context())
	if !errors.Is(err, config.ErrSource) || !errors.Is(err, forge.ErrRestartRequired) {
		t.Fatalf("expected HTTP source and restart errors, got %v", err)
	}
	if got, err := RegistryFrom(a); err != nil || got != registry || a.Config().Version() != version {
		t.Fatalf("failed reload changed the registry or snapshot: %v", err)
	}
}

func TestShadowedNaNDoesNotBlockLoggerReload(t *testing.T) {
	root := t.TempDir()
	writeConfig(t, root, "base/httpclient.toml", "[httpclient]\nenabled=true")
	writeConfig(t, root, "base/services/api.toml", "base_url='https://api.example/'\n[retry]\nmultiplier = nan")
	writeConfig(t, root, "development/services/api.toml", "[retry]\nmultiplier = 2.0")
	writeConfig(t, root, "development/logger.toml", "[logger]\nmin_level='info'")
	a, e := forge.New(forge.WithConfigDir(root), forge.WithEnvironment(config.Development), forge.WithModules(logmodule.New(), New()))
	if e != nil {
		t.Fatal(e)
	}
	if e = a.Start(t.Context()); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		ctx, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		_ = a.Shutdown(ctx)
	})
	old := a.Config().Version()
	writeConfig(t, root, "development/logger.toml", "[logger]\nmin_level='debug'")
	if err := a.ReloadConfig(t.Context()); err != nil {
		t.Fatalf("shadowed NaN blocked an unrelated logger reload: %v", err)
	}
	if a.Config().Version() <= old {
		t.Fatal("logger change was not applied")
	}
	// A genuine edit to the shadowed value must still require a restart.
	old = a.Config().Version()
	writeConfig(t, root, "base/services/api.toml", "base_url='https://api.example/'\n[retry]\nmultiplier = 3.0")
	if err := a.ReloadConfig(t.Context()); !errors.Is(err, forge.ErrRestartRequired) || a.Config().Version() != old {
		t.Fatalf("shadowed edit not detected: %v", err)
	}
}
