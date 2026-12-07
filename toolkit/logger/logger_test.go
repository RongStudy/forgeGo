package logger_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/logger"
	"go.uber.org/zap"
)

func TestFullThresholdMatrix(t *testing.T) {
	levels := []logger.Level{logger.DebugLevel, logger.TraceLevel, logger.InfoLevel, logger.WarnLevel, logger.ErrorLevel, logger.DPanicLevel, logger.PanicLevel, logger.FatalLevel}
	for index, threshold := range levels {
		t.Run(threshold.String(), func(t *testing.T) {
			var b bytes.Buffer
			c := logger.DefaultConfig()
			c.MinLevel = strings.ToLower(threshold.String())
			c.StacktraceLevel = "none"
			l, e := logger.New(c, logger.WithOutput(&b, nil))
			if e != nil {
				t.Fatal(e)
			}
			defer checkClose(t, l)
			methods := []func(string, ...logger.Field){l.Debug, l.Trace, l.Info, l.Warn, l.Error, l.DPanic, l.Panic, l.Fatal}
			for i, event := range levels {
				methods[i](event.String())
			}
			lines := strings.Split(strings.TrimSpace(b.String()), "\n")
			if len(lines) != len(levels)-index {
				t.Fatalf("wrong threshold output: %s", b.String())
			}
			for i, line := range lines {
				var v map[string]any
				if e := json.Unmarshal([]byte(line), &v); e != nil {
					t.Fatal(e)
				}
				if v["level"] != levels[index+i].String() {
					t.Fatal(v)
				}
			}
		})
	}
}

func TestNativeDebugAndContextTraceUseCorrectThreshold(t *testing.T) {
	var out bytes.Buffer
	cfg := logger.DefaultConfig()
	cfg.MinLevel, cfg.StacktraceLevel, cfg.Caller = "debug", "trace", true
	l, err := logger.New(cfg, logger.WithOutput(&out, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, l)
	l.Raw().Debug("native debug")
	ctx := logger.WithIDs(t.Context(), "req", "trace", "span")
	l.TraceContext(ctx, "context trace", zap.String("password", "hidden"))
	if err := l.SetMinLevel(logger.TraceLevel); err != nil {
		t.Fatal(err)
	}
	l.Raw().Debug("filtered native debug")
	l.DebugContext(ctx, "filtered context debug")
	d := json.NewDecoder(&out)
	for i, level := range []string{"DEBUG", "TRACE"} {
		var got map[string]any
		if err := d.Decode(&got); err != nil {
			t.Fatal(err)
		}
		if got["level"] != level || (got["stack"] != nil) != (i == 1) {
			t.Fatalf("wrong level or stack: %v", got)
		}
		if i == 1 && (got["request_id"] != "req" || got["trace_id"] != "trace" || got["span_id"] != "span" || got["password"] != "[REDACTED]" || !strings.Contains(fmt.Sprint(got["caller"]), "logger_test.go:")) {
			t.Fatalf("context event missing expected fields: %v", got)
		}
	}
	if d.More() {
		t.Fatal("DEBUG passed a TRACE threshold")
	}
}
func TestNativeHooksAndTrace(t *testing.T) {
	var b bytes.Buffer
	c := logger.DefaultConfig()
	c.MinLevel = "trace"
	l, e := logger.New(c, logger.WithOutput(&b, nil))
	if e != nil {
		t.Fatal(e)
	}
	defer checkClose(t, l)
	l.Trace("trace")
	l.Raw().DPanic("native dpanic")
	l.Raw().Panic("native panic")
	l.Raw().Fatal("native fatal")
	if !strings.Contains(b.String(), `"level":"TRACE"`) || !strings.Contains(b.String(), "native fatal") {
		t.Fatal(b.String())
	}
}

func TestNativeAndWrappedCallerStackAndNamespaces(t *testing.T) {
	var b bytes.Buffer
	c := logger.DefaultConfig()
	c.Caller, c.StacktraceLevel = true, "error"
	l, err := logger.New(c, logger.WithOutput(&b, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, l)
	child := l.Named("child").With(zap.Namespace("details"), zap.Int("static", 1))
	child.Raw().Error("raw", zap.Namespace("nested"), zap.Int("count", 3), zap.String("token", "raw-secret"))
	child.Error("wrapped", zap.Int("count", 4))
	child.With(zap.Namespace("credentials")).Warn("hidden", zap.String("unrelated", "scope-secret"))
	if strings.Contains(b.String(), "raw-secret") || strings.Contains(b.String(), "scope-secret") {
		t.Fatal(b.String())
	}
	d := json.NewDecoder(&b)
	for i, message := range []string{"raw", "wrapped", "hidden"} {
		var row map[string]any
		if err := d.Decode(&row); err != nil {
			t.Fatal(err)
		}
		caller, _ := row["caller"].(string)
		if row["message"] != message || !strings.Contains(caller, "logger_test.go:") || (row["stack"] != nil) != (i != 2) || row["count"] != nil {
			t.Fatalf("unexpected source or scope: %v", row)
		}
		details, _ := row["details"].(map[string]any)
		if details["static"] != float64(1) {
			t.Fatal(details)
		}
		switch i {
		case 0:
			nested, _ := details["nested"].(map[string]any)
			if nested["count"] != float64(3) || nested["token"] != "[REDACTED]" {
				t.Fatal(details)
			}
		case 1:
			if details["count"] != float64(4) {
				t.Fatal(details)
			}
		case 2:
			if details["credentials"] != "[REDACTED]" || details["unrelated"] != nil || row["unrelated"] != nil {
				t.Fatal(details)
			}
		}
	}
}
func TestFieldsContextRedactionAndLazy(t *testing.T) {
	var b bytes.Buffer
	c := logger.DefaultConfig()
	l, e := logger.New(c, logger.WithOutput(&b, nil))
	if e != nil {
		t.Fatal(e)
	}
	defer checkClose(t, l)
	called := false
	l.Lazy(logger.TraceLevel, "discard", func() []logger.Field { called = true; return nil })
	if called {
		t.Fatal("eager field evaluation")
	}
	ctx := logger.WithIDs(context.Background(), "request", "trace", "span")
	l.WithContext(ctx).Named("service").With(zap.String("password", "hidden-password")).Info("hello", zap.Any("nested", map[string]string{"token": "hidden-token", "visible": "ok"}), zap.Any("struct", struct{ Password string }{"hidden-struct"}))
	if strings.Contains(b.String(), "hidden-") {
		t.Fatal("secret leaked")
	}
	for _, s := range []string{"request_id", "trace_id", "span_id", "service", "ok"} {
		if !strings.Contains(b.String(), s) {
			t.Fatal("missing " + s)
		}
	}
}

// zap.Time fields go through the same EncodeTime as the entry timestamp, so
// they must follow the configured timezone and layout.
func TestTimeFieldsFollowConfiguredLayoutAndTimezone(t *testing.T) {
	var b bytes.Buffer
	c := logger.DefaultConfig()
	c.Timezone = "Asia/Shanghai"
	c.TimeFormat = "2006-01-02 15:04:05"
	l, e := logger.New(c, logger.WithOutput(&b, nil))
	if e != nil {
		t.Fatal(e)
	}
	defer checkClose(t, l)
	at := time.Date(2026, 11, 27, 0, 30, 0, 0, time.UTC)
	l.Info("event", zap.Time("at", at), zap.Any("any", at), zap.Duration("took", 1500*time.Millisecond))
	var rec map[string]any
	if e := json.Unmarshal(b.Bytes(), &rec); e != nil {
		t.Fatal(e, b.String())
	}
	for _, key := range []string{"at", "any"} {
		if rec[key] != "2026-11-27 08:30:00" {
			t.Fatalf("%s ignored configured layout/timezone: %v", key, rec[key])
		}
	}
	if rec["took"] != "1.5s" {
		t.Fatalf("duration encoding changed: %v", rec["took"])
	}
}

// Typed timestamp arrays and nested fields follow the same layout and
// timezone as scalar timestamps, and redaction still applies around them.
func TestTimeArraysFollowConfiguredLayoutAndTimezone(t *testing.T) {
	var b bytes.Buffer
	c := logger.DefaultConfig()
	c.Timezone = "Asia/Shanghai"
	c.TimeFormat = "2006-01-02 15:04:05"
	l, e := logger.New(c, logger.WithOutput(&b, nil))
	if e != nil {
		t.Fatal(e)
	}
	defer checkClose(t, l)
	at := time.Date(2026, 11, 27, 0, 30, 0, 0, time.UTC)
	l.Info("event",
		zap.Time("scalar", at),
		zap.Times("array", []time.Time{at, at.Add(time.Hour)}),
		zap.Any("nested", map[string]any{"when": []time.Time{at}, "token": "secret", "inner": map[string]any{"at": at}}),
		zap.Namespace("ns"), zap.Times("ns_array", []time.Time{at}),
	)
	var rec map[string]any
	if e := json.Unmarshal(b.Bytes(), &rec); e != nil {
		t.Fatal(e, b.String())
	}
	const first, second = "2026-11-27 08:30:00", "2026-11-27 09:30:00"
	if rec["scalar"] != first {
		t.Fatalf("scalar: %v", rec["scalar"])
	}
	if got, _ := rec["array"].([]any); len(got) != 2 || got[0] != first || got[1] != second {
		t.Fatalf("array ignored configured layout/timezone: %v", rec["array"])
	}
	nested, _ := rec["nested"].(map[string]any)
	if when, _ := nested["when"].([]any); len(when) != 1 || when[0] != first {
		t.Fatalf("nested array: %v", nested["when"])
	}
	if inner, _ := nested["inner"].(map[string]any); inner["at"] != first {
		t.Fatalf("nested scalar: %v", nested["inner"])
	}
	if nested["token"] != "[REDACTED]" || strings.Contains(b.String(), "secret") {
		t.Fatalf("redaction weakened: %s", b.String())
	}
	if ns, _ := rec["ns"].(map[string]any); ns == nil {
		t.Fatalf("namespaced array missing: %s", b.String())
	} else if got, _ := ns["ns_array"].([]any); len(got) != 1 || got[0] != first {
		t.Fatalf("namespaced array: %v", ns["ns_array"])
	}
}

func TestCyclicFieldsAreSafelyRedacted(t *testing.T) {
	var b bytes.Buffer
	l, err := logger.New(logger.DefaultConfig(), logger.WithOutput(&b, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, l)
	shared := map[string]any{"visible": "value"}
	m := map[string]any{"token": "log-secret", "first": shared, "second": shared}
	s := make([]any, 1)
	m["cycle"] = s
	s[0] = m
	l.With(zap.Any("details", m)).Info("cyclic object", zap.Any("slice", s))
	var got map[string]any
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	details := got["details"].(map[string]any)
	if strings.Contains(b.String(), "log-secret") || details["cycle"].([]any)[0] != "[UNENCODABLE]" ||
		details["first"].(map[string]any)["visible"] != "value" || details["second"].(map[string]any)["visible"] != "value" {
		t.Fatal(b.String())
	}
}
func checkClose(t *testing.T, l *logger.Logger) {
	t.Helper()
	if err := l.Close(); err != nil {
		t.Errorf("close logger: %v", err)
	}
}

func TestOutputsCloseAndDisabled(t *testing.T) {
	for _, out := range []string{"stdout", "stderr", "file", "both"} {
		t.Run(out, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			c := logger.DefaultConfig()
			c.Output = out
			c.Format = "console"
			c.File.Filename = filepath.Join(t.TempDir(), "app.log")
			l, e := logger.New(c, logger.WithOutput(&stdout, &stderr))
			if e != nil {
				t.Fatal(e)
			}
			child := l.With(zap.String("service", "test"))
			child.Info("once")
			if e := l.Sync(); e != nil {
				t.Fatal(e)
			}
			if e := l.Close(); e != nil {
				t.Fatal(e)
			}
			if e := l.Close(); e != nil {
				t.Fatal(e)
			}
			child.Info("after-close")
			if e := l.SetMinLevel(logger.TraceLevel); !errors.Is(e, logger.ErrClosed) {
				t.Fatal(e)
			}
			if strings.Contains(stdout.String()+stderr.String(), "after-close") {
				t.Fatal("closed output")
			}
			if out == "file" || out == "both" {
				b, e := os.ReadFile(c.File.Filename)
				if e != nil || strings.Count(string(b), "once") != 1 {
					t.Fatal("file destination mismatch")
				}
			}
			if out == "stdout" || out == "both" {
				if strings.Count(stdout.String(), "once") != 1 {
					t.Fatal("stdout duplicate/missing")
				}
			}
			if out == "stderr" && strings.Count(stderr.String(), "once") != 1 {
				t.Fatal("stderr missing")
			}
		})
	}
	c := logger.Config{Enabled: false, Output: "file", File: logger.FileConfig{Filename: filepath.Join(t.TempDir(), "missing", "file")}}
	l, e := logger.New(c)
	if e != nil {
		t.Fatal(e)
	}
	l.Fatal("disabled")
	_ = l.Close()
	if _, e := os.Stat(c.File.Filename); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("disabled logger opened file")
	}
}
func TestConcurrentLevelAndClose(t *testing.T) {
	var b bytes.Buffer
	l, e := logger.New(logger.DefaultConfig(), logger.WithOutput(&b, nil))
	if e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			child := l.Named("child")
			for i := range 100 {
				_ = l.SetMinLevel(logger.Level(i%8 - 2))
				child.Debug("concurrent")
				child.Trace("trace")
				_ = child.MinLevel()
			}
		})
	}
	wg.Go(func() { _ = l.Close() })
	wg.Wait()
	if e := l.SetMinLevel(logger.Level(99)); !errors.Is(e, logger.ErrLevel) {
		t.Fatal(e)
	}
}
func TestInvalidConfigAndLevels(t *testing.T) {
	for _, name := range []string{"trace", "debug", "info", "warn", "error", "dpanic", "panic", "fatal"} {
		v, e := logger.ParseLevel(name)
		if e != nil || !strings.EqualFold(v.String(), name) {
			t.Fatal(name)
		}
	}
	if _, e := logger.ParseLevel("nope"); !errors.Is(e, logger.ErrLevel) {
		t.Fatal(e)
	}
	if got := logger.Level(99).String(); got != "INVALID" {
		t.Fatal(got)
	}
	for i := range 7 {
		c := logger.DefaultConfig()
		switch i {
		case 0:
			c.MinLevel = "bad"
		case 1:
			c.Format = "bad"
		case 2:
			c.Output = "bad"
		case 3:
			c.StacktraceLevel = "bad"
		case 4:
			c.Timezone = "bad/zone"
		case 5:
			c.Output = "file"
		case 6:
			c.Output = "file"
			c.File.Filename = "x"
			c.File.MaxSizeMB = 0
		}
		if _, e := logger.New(c); e == nil {
			t.Fatal(fmt.Sprint("accepted invalid config ", i))
		}
	}
}
