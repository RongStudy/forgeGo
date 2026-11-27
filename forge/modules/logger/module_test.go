package logger_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
	"github.com/RongStudy/forgeGo/toolkit/config"
	"github.com/RongStudy/forgeGo/toolkit/logger"
)

type blockedOutput struct{ entered, release chan struct{} }

func (w blockedOutput) Write(b []byte) (int, error) {
	close(w.entered)
	<-w.release
	return len(b), nil
}

func TestShutdownDoesNotWaitForBorrowedOutput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "forge.log")
	w := blockedOutput{make(chan struct{}), make(chan struct{})}
	release := sync.OnceFunc(func() { close(w.release) })
	defer release()
	m := logmodule.New(logger.WithOutput(w, nil))
	a, err := forge.New(forge.WithEnvironment(config.Test), forge.WithConfigDir(dir), forge.WithModules(m), forge.WithOverrides(map[string]any{
		"app":    map[string]any{"shutdown_timeout": "500ms"},
		"logger": map[string]any{"output": "both", "file": map[string]any{"filename": path}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	l, err := logmodule.Get(a)
	if err != nil {
		t.Fatal(err)
	}
	logged := make(chan struct{})
	go func() { defer close(logged); l.Info("record before shutdown") }()
	t.Cleanup(func() { release(); <-logged; _ = a.Shutdown(context.Background()) })
	select {
	case <-w.entered:
	case <-time.After(time.Second):
		t.Fatal("borrowed output not entered")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- a.Shutdown(context.Background()) }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown is stuck behind borrowed output")
	}
	select {
	case <-a.Done():
	default:
		t.Fatal("app did not reach terminal state")
	}
	if err := a.Shutdown(t.Context()); err != nil || !errors.Is(l.SetMinLevel(logger.TraceLevel), logger.ErrClosed) {
		t.Fatal("shutdown was not repeatable", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "record before shutdown") {
		t.Fatal("owned file did not retain the record", err)
	}
	cfg := logger.DefaultConfig()
	cfg.Output, cfg.File.Filename = "file", path
	newOwner, err := logger.New(cfg)
	if err != nil {
		t.Fatal("owned file was not released", err)
	}
	if err := newOwner.Close(); err != nil {
		t.Fatal(err)
	}
}
