//go:build dev

package dev

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fsnotify/fsnotify"
)

type fakeSubscriptions map[string]bool

func (w fakeSubscriptions) Add(path string) error    { w[path] = true; return nil }
func (w fakeSubscriptions) Remove(path string) error { delete(w, path); return nil }
func (w fakeSubscriptions) WatchList() []string {
	paths := make([]string, 0, len(w))
	for path := range w {
		paths = append(paths, path)
	}
	return paths
}

func TestOverflowRepairsDirectorySubscriptionsBeforeReload(t *testing.T) {
	root := filepath.Join(t.TempDir(), "config")
	old := filepath.Join(root, "old")
	if err := os.MkdirAll(old, 0700); err != nil {
		t.Fatal(err)
	}
	w := fakeSubscriptions{}
	target := &targets{dirs: map[string]bool{root: true}, watched: make(map[string]os.FileInfo), recursive: true}
	if err := target.addTree(w, root); err != nil {
		t.Fatal(err)
	}
	newDir := filepath.Join(root, "added", "nested")
	if err := os.MkdirAll(newDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	// Drop a current native subscription and omit the new directory event.
	delete(w, root)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events, errs := make(chan fsnotify.Event), make(chan error, 1)
	reported := make(chan error, 4)
	reloads := make(chan []string, 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		target.run(ctx, w, events, errs, WatchOptions{Debounce: time.Millisecond, OnError: func(err error) { reported <- err }}, func(context.Context) error {
			reloads <- w.WatchList()
			return nil
		}, false, nil) // Linux path: no periodic snapshot.
	}()
	t.Cleanup(func() { cancel(); <-done })
	errs <- fsnotify.ErrEventOverflow
	select {
	case got := <-reported:
		if !errors.Is(got, fsnotify.ErrEventOverflow) {
			t.Fatal(got)
		}
	case <-time.After(time.Second):
		t.Fatal("overflow was not reported")
	}
	select {
	case paths := <-reloads:
		if !slices.Contains(paths, newDir) || !slices.Contains(paths, root) || !slices.Contains(paths, filepath.Dir(root)) || slices.Contains(paths, old) {
			t.Fatal("incorrect subscriptions when reloading after overflow", paths)
		}
	case <-time.After(time.Second):
		t.Fatal("no reload after overflow")
	}
	select {
	case events <- fsnotify.Event{Name: filepath.Join(newDir, "settings.toml"), Op: fsnotify.Write}:
	case <-time.After(time.Second):
		t.Fatal("watcher did not resume receiving events")
	}
	select {
	case <-reloads:
	case <-time.After(time.Second):
		t.Fatal("no reload for a write in the recovered directory")
	}
}

func TestDebounceReconcilesMissedFinalReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.toml")
	write := func(t *testing.T, value string) {
		t.Helper()
		if err := os.WriteFile(path+".tmp", []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".tmp", path); err != nil {
			t.Fatal(err)
		}
	}
	write(t, "initial")
	target := &targets{files: map[string]bool{path: true}}
	subscriptions := fakeSubscriptions{}
	baseline, err := target.snapshot(subscriptions)
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		events := make(chan fsnotify.Event)
		reloaded := make(chan string, 4)
		const debounce = 50 * time.Millisecond
		go target.run(ctx, subscriptions, events, nil, WatchOptions{Debounce: debounce, OnError: func(err error) { t.Error(err) }}, func(context.Context) error {
			value, err := os.ReadFile(path)
			if err == nil {
				reloaded <- string(value)
			}
			return err
		}, false, baseline)

		write(t, "first replacement")
		events <- fsnotify.Event{Name: path, Op: fsnotify.Create}
		synctest.Wait()
		write(t, "final replacement") // Simulate a dropped native notification.
		time.Sleep(debounce + time.Millisecond)
		synctest.Wait()
		select {
		case value := <-reloaded:
			t.Fatalf("reloaded before the final replacement settled: %q", value)
		default:
		}
		select {
		case value := <-reloaded:
			if value != "final replacement" {
				t.Fatalf("reloaded %q, want the final replacement", value)
			}
		case <-time.After(125 * time.Millisecond):
			t.Fatal("debounce did not reload the final replacement")
		}
		time.Sleep(250 * time.Millisecond) // Include the subsequent reconciliation tick.
		synctest.Wait()
		select {
		case value := <-reloaded:
			t.Fatalf("unexpected second reload: %q", value)
		default:
		}
	})
}
