package logger_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
	"github.com/RongStudy/forgeGo/toolkit/config"
	"github.com/RongStudy/forgeGo/toolkit/logcontext"
	"github.com/RongStudy/forgeGo/toolkit/logger"
)

func TestForgeContextLoggingAndParentContext(t *testing.T) {
	var out bytes.Buffer
	a, err := forge.New(forge.WithEnvironment(config.Test), forge.WithConfigDir(t.TempDir()),
		forge.WithModules(logmodule.New(logger.WithOutput(&out, nil))),
		forge.WithOverrides(map[string]any{"logger": map[string]any{"min_level": "trace", "stacktrace_level": "none"}}))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	parent := logcontext.WithIDs(t.Context(), logcontext.IDs{Request: "r-1", Trace: "t-1", Span: "s-1"})
	parent, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	ctx := a.Context(parent)
	var standard context.Context = ctx
	deadline, ok := standard.Deadline()
	want, _ := parent.Deadline()
	if !ok || !deadline.Equal(want) || standard.Done() != parent.Done() || ctx.App() != a {
		t.Fatal("Forge Context must retain its parent and App")
	}
	ctx.Debug("filtered")
	ctx.Trace("trace", slog.Group("details", slog.String("password", "secret")))
	ctx.Info("info")
	ctx.Warn("warn")
	ctx.Error("error")
	ctx.DPanic("dpanic")
	ctx.Panic("panic")
	ctx.Fatal("fatal")
	decoder := json.NewDecoder(&out)
	for _, level := range []string{"TRACE", "INFO", "WARN", "ERROR", "DPANIC", "PANIC", "FATAL"} {
		var event map[string]any
		if err := decoder.Decode(&event); err != nil {
			t.Fatal(err)
		}
		if event["request_id"] != "r-1" || event["trace_id"] != "t-1" || event["span_id"] != "s-1" || event["level"] != level || event["service"] != "forge-app" || event["environment"] != "test" {
			t.Fatalf("unexpected structured log: %v", event)
		}
		if level == "TRACE" && event["details"].(map[string]any)["password"] != "[REDACTED]" {
			t.Fatal("grouped secret was not redacted")
		}
	}
	var event any
	if err := decoder.Decode(&event); !errors.Is(err, io.EOF) {
		t.Fatalf("extra output: %v (%v)", event, err)
	}
	cancel()
	if !errors.Is(standard.Err(), context.Canceled) || !errors.Is(context.Cause(standard), context.Canceled) {
		t.Fatal("Forge Context lost parent cancellation")
	}
}

func TestForgeAppLoggingWithStandardContext(t *testing.T) {
	var out bytes.Buffer
	a, err := forge.New(forge.WithEnvironment(config.Test), forge.WithConfigDir(t.TempDir()),
		forge.WithModules(logmodule.New(logger.WithOutput(&out, nil))),
		forge.WithOverrides(map[string]any{"logger": map[string]any{"min_level": "trace", "stacktrace_level": "none"}}))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	ctx := logcontext.WithIDs(t.Context(), logcontext.IDs{Request: "r-1", Trace: "t-1", Span: "s-1"})
	a.Debug(ctx, "filtered")
	if out.Len() != 0 {
		t.Fatalf("trace threshold should filter debug: %s", out.String())
	}
	log, err := logmodule.Get(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := log.SetMinLevel(logger.DebugLevel); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		level string
		write func(context.Context, string, ...slog.Attr)
	}{
		{"DEBUG", a.Debug}, {"TRACE", a.Trace}, {"INFO", a.Info}, {"WARN", a.Warn},
		{"ERROR", a.Error}, {"DPANIC", a.DPanic}, {"PANIC", a.Panic}, {"FATAL", a.Fatal},
	} {
		t.Run(tc.level, func(t *testing.T) {
			out.Reset()
			tc.write(ctx, "item loaded", slog.String("item_id", "42"))
			var event map[string]any
			if err := json.Unmarshal(out.Bytes(), &event); err != nil {
				t.Fatal(err)
			}
			if event["level"] != tc.level || event["message"] != "item loaded" || event["item_id"] != "42" ||
				event["request_id"] != "r-1" || event["trace_id"] != "t-1" || event["span_id"] != "s-1" ||
				event["service"] != "forge-app" || event["environment"] != "test" {
				t.Fatalf("unexpected structured log: %v", event)
			}
		})
	}
}

func TestForgeLoggingReportsCallSite(t *testing.T) {
	var out bytes.Buffer
	a, err := forge.New(forge.WithEnvironment(config.Test), forge.WithConfigDir(t.TempDir()),
		forge.WithModules(logmodule.New(logger.WithOutput(&out, nil))),
		forge.WithOverrides(map[string]any{"logger": map[string]any{"caller": true, "stacktrace_level": "info"}}))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	toolkit, err := logmodule.Get(a)
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	ctx := a.Context(t.Context())
	_, file, contextLine, _ := runtime.Caller(0)
	ctx.Info("context")
	bound := forge.FromContext(context.WithoutCancel(ctx))
	_, _, boundLine, _ := runtime.Caller(0)
	bound.Info("recovered from standard context")
	_, _, appLine, _ := runtime.Caller(0)
	a.Log(ctx, slog.LevelInfo, "app")
	_, _, appInfoLine, _ := runtime.Caller(0)
	a.Info(t.Context(), "app info")
	_, _, toolkitLine, _ := runtime.Caller(0)
	toolkit.InfoContext(ctx, "toolkit")
	_, _, rawLine, _ := runtime.Caller(0)
	toolkit.Raw().Info("raw")

	decoder := json.NewDecoder(&out)
	for _, line := range []int{contextLine + 1, boundLine + 1, appLine + 1, appInfoLine + 1, toolkitLine + 1, rawLine + 1} {
		var entry struct{ Caller, Stack string }
		if err := decoder.Decode(&entry); err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("%s:%d", filepath.Base(file), line)
		_, frames, _ := strings.Cut(entry.Stack, "\n")
		firstFrame, _, _ := strings.Cut(frames, "\n")
		if !strings.HasSuffix(entry.Caller, "/"+want) || !strings.HasSuffix(firstFrame, "/"+want) {
			t.Fatalf("caller = %q, first stack frame = %q, want %s", entry.Caller, firstFrame, want)
		}
	}
}

func TestForgeFallbackReportsCallSite(t *testing.T) {
	var out bytes.Buffer
	fallback := slog.New(slog.NewJSONHandler(&out, &slog.HandlerOptions{AddSource: true}))
	a, err := forge.New(forge.WithEnvironment(config.Test), forge.WithConfigDir(t.TempDir()), forge.WithFallbackLogger(fallback))
	if err != nil {
		t.Fatal(err)
	}
	ctx := a.Context(t.Context())
	_, file, contextLine, _ := runtime.Caller(0)
	ctx.Info("fallback")
	_, _, appInfoLine, _ := runtime.Caller(0)
	a.Info(t.Context(), "app fallback")
	decoder := json.NewDecoder(&out)
	for _, line := range []int{contextLine + 1, appInfoLine + 1} {
		var entry struct{ Source slog.Source }
		if err := decoder.Decode(&entry); err != nil {
			t.Fatal(err)
		}
		if entry.Source.File != file || entry.Source.Line != line {
			t.Fatalf("source = %v, want %s:%d", entry.Source, file, line)
		}
	}
}

func TestLoggerConfigFileCalendar(t *testing.T) {
	want := filepath.Join(t.TempDir(), "app-{Ym}.log")
	t.Setenv("FORGE_LOGGER_FILENAME", want)
	a, err := forge.New(forge.WithEnvironment(config.Test), forge.WithConfigDir(t.TempDir()),
		forge.WithModules(logmodule.New()), forge.WithOverrides(map[string]any{
			"logger": map[string]any{"output": "file", "file": map[string]any{"max_size_mb": 0}},
		}))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	a.Context(t.Context()).Info("calendar record")
	if err := a.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(want); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("literal template unexpectedly created: %v", err)
	}
	files, err := filepath.Glob(filepath.Join(filepath.Dir(want), "app-*.log"))
	if err != nil || len(files) == 0 || len(files) > 2 {
		t.Fatalf("missing calendar output: %v (%v)", files, err)
	}
	var text string
	for _, file := range files {
		if _, err := time.Parse("200601", strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), "app-"), ".log")); err != nil {
			t.Fatalf("unexpected month filename %q: %v", file, err)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text += string(data)
	}
	if !strings.Contains(text, "calendar record") {
		t.Fatal("missing calendar record")
	}
}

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
