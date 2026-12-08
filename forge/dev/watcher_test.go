//go:build dev

package dev_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RongStudy/forgeGo/forge/dev"

	"go.uber.org/goleak"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}
func replacement(t *testing.T, path, text string) {
	t.Helper()
	tmp := path + ".tmp"
	write(t, tmp, text)
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}
func await(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(4 * time.Second):
		t.Fatal("watch callback not received")
	}
}

func awaitValue(t *testing.T, values <-chan string, want string) {
	t.Helper()
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case value := <-values:
			if value == want {
				return
			}
		case <-deadline.C:
			t.Fatalf("did not observe %q", want)
		}
	}
}

func quiet(t *testing.T, ch <-chan struct{}, duration time.Duration) {
	t.Helper()
	select {
	case <-ch:
		t.Fatal("unexpected reload")
	case <-time.After(duration):
	}
}

func closeWatcher(t *testing.T, w *dev.Watcher) {
	t.Helper()
	if err := w.Close(); err != nil {
		t.Error(err)
	}
}

func TestFileAtomicReplaceAndFiltering(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "logger.toml")
	write(t, path, "old")
	values := make(chan string, 10)
	// Windows may deny replacement while the reload callback has the file open.
	var fileMu sync.Mutex
	w, e := dev.Watch(t.Context(), dev.WatchOptions{Files: []string{path}, Debounce: 80 * time.Millisecond}, func(ctx context.Context) error {
		fileMu.Lock()
		value, err := os.ReadFile(path)
		fileMu.Unlock()
		if err != nil {
			return err
		}
		select {
		case values <- string(value):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { closeWatcher(t, w) })
	write(t, filepath.Join(root, "other.toml"), "ignored")
	write(t, path+".swp", "ignored")
	if e := os.Chmod(path, 0640); e != nil {
		t.Fatal(e)
	}
	select {
	case value := <-values:
		t.Fatalf("unrelated changes triggered reload of %q", value)
	case <-time.After(160 * time.Millisecond):
	}
	replace := func(value string) {
		fileMu.Lock()
		defer fileMu.Unlock()
		replacement(t, path, value)
	}
	for _, want := range []string{"new", "again"} {
		replace(want)
		awaitValue(t, values, want)
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	await(t, w.Done())
}

func TestFileWatchRecoversAfterParentReplacement(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "config")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(parent, "feature.toml")
	write(t, path, "old")
	values := make(chan string, 16)
	w, err := dev.Watch(t.Context(), dev.WatchOptions{Files: []string{path}, Debounce: 50 * time.Millisecond}, func(context.Context) error {
		b, _ := os.ReadFile(path)
		values <- string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeWatcher(t, w)
	if err := os.Rename(parent, filepath.Join(root, "old-config")); err != nil {
		t.Fatal(err)
	}
	awaitValue(t, values, "")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	replacement(t, path, "new")
	awaitValue(t, values, "new")
	replacement(t, path, "later")
	awaitValue(t, values, "later")
}
func TestDirectoryAndRecursiveNewSubdirectories(t *testing.T) {
	for _, recursive := range []bool{false, true} {
		t.Run(map[bool]string{false: "direct", true: "recursive"}[recursive], func(t *testing.T) {
			root := t.TempDir()
			sub := filepath.Join(root, "sub", "nested")
			if e := os.MkdirAll(sub, 0700); e != nil {
				t.Fatal(e)
			}
			calls := make(chan struct{}, 20)
			w, e := dev.Watch(context.Background(), dev.WatchOptions{Dirs: []string{root}, Recursive: recursive, Debounce: 40 * time.Millisecond}, func(context.Context) error { calls <- struct{}{}; return nil })
			if e != nil {
				t.Fatal(e)
			}
			defer closeWatcher(t, w)
			replacement(t, filepath.Join(root, "direct.toml"), "direct")
			await(t, calls)
			replacement(t, filepath.Join(sub, "nested.toml"), "nested")
			if !recursive {
				quiet(t, calls, 150*time.Millisecond)
				return
			}
			await(t, calls)
			newdir := filepath.Join(root, "new", "sub")
			if e := os.MkdirAll(newdir, 0700); e != nil {
				t.Fatal(e)
			}
			await(t, calls)
			quiet(t, calls, 100*time.Millisecond)
			replacement(t, filepath.Join(newdir, "new.toml"), "new nested")
			await(t, calls)
		})
	}
}
func TestCloseCancelsAndWaitsForCallback(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	root := t.TempDir()
	started, exited := make(chan struct{}), make(chan struct{})
	w, e := dev.Watch(context.Background(), dev.WatchOptions{Dirs: []string{root}, Debounce: time.Millisecond}, func(ctx context.Context) error { close(started); <-ctx.Done(); close(exited); return ctx.Err() })
	if e != nil {
		t.Fatal(e)
	}
	defer closeWatcher(t, w)
	write(t, filepath.Join(root, "new.toml"), "value")
	await(t, started)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if e := w.Close(); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	await(t, exited)
	await(t, w.Done())
}
func TestWatcherErrorsAndParentCancellation(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sentinel := errors.New("reload failure")
	errs := make(chan error, 2)
	var calls atomic.Int32
	w, e := dev.Watch(ctx, dev.WatchOptions{Dirs: []string{root}, Debounce: 20 * time.Millisecond, OnError: func(err error) { errs <- err }}, func(context.Context) error { calls.Add(1); return sentinel })
	if e != nil {
		t.Fatal(e)
	}
	defer closeWatcher(t, w)
	replacement(t, filepath.Join(root, "value.toml"), "x")
	select {
	case err := <-errs:
		if !errors.Is(err, sentinel) {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("no error callback")
	}
	cancel()
	await(t, w.Done())
	if calls.Load() != 1 {
		t.Fatal("undebounced callbacks")
	}
}

func TestFileWatchRejectsDirectoryAndAcceptsMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.toml")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	reloaded := make(chan struct{}, 2)
	reload := func(context.Context) error {
		reloaded <- struct{}{}
		return nil
	}
	opts := dev.WatchOptions{Files: []string{path}, Debounce: 20 * time.Millisecond}
	w, err := dev.Watch(t.Context(), opts, reload)
	if w != nil {
		closeWatcher(t, w)
		t.Fatal("directory accepted as a file target")
	}
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("directory watch error = %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	w, err = dev.Watch(t.Context(), opts, reload)
	if err != nil {
		t.Fatalf("missing file rejected: %v", err)
	}
	defer closeWatcher(t, w)
	replacement(t, path, "name = 'created'")
	await(t, reloaded)
}
func TestBadTargets(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "settings.toml")
	write(t, file, "name = 'test'")
	for _, opts := range []dev.WatchOptions{
		{},
		{Dirs: []string{root}, Debounce: -1},
		{Files: []string{filepath.Join(root, "hidden.tmp")}},
		{Dirs: []string{filepath.Join(root, "absent")}},
		{Dirs: []string{""}},
		{Dirs: []string{file}, Recursive: true},
	} {
		if w, e := dev.Watch(context.Background(), opts, func(context.Context) error { return nil }); w != nil || e == nil {
			if w != nil {
				_ = w.Close()
			}
			t.Fatal("invalid watch target accepted")
		}
	}
}
