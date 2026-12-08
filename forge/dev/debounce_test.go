//go:build dev

package dev

import (
	"context"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fsnotify/fsnotify"
)

func TestDebounceCoalescesFileEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.toml")
	unrelated := filepath.Join(filepath.Dir(path), "other.toml")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		target := &targets{files: map[string]bool{path: true}}
		events := make(chan fsnotify.Event)
		reloads := make(chan time.Time, 8)
		const debounce = 80 * time.Millisecond
		go target.run(ctx, fakeSubscriptions{}, events, nil, WatchOptions{Debounce: debounce, OnError: func(err error) { t.Error(err) }}, func(context.Context) error {
			reloads <- time.Now()
			return nil
		}, false, nil)

		for range 5 {
			events <- fsnotify.Event{Name: path, Op: fsnotify.Create}
			synctest.Wait()
			time.Sleep(debounce / 2)
		}
		wantFirst := time.Now().Add(debounce / 2)
		// Unrelated writes and chmod must not extend the active debounce window.
		events <- fsnotify.Event{Name: unrelated, Op: fsnotify.Write}
		events <- fsnotify.Event{Name: path, Op: fsnotify.Chmod}
		synctest.Wait()
		time.Sleep(debounce/2 - time.Nanosecond)
		synctest.Wait()
		if len(reloads) != 0 {
			t.Fatalf("reloaded %d times before the final event settled", len(reloads))
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if len(reloads) != 1 {
			t.Fatalf("reloaded %d times, want one", len(reloads))
		}
		if got := <-reloads; !got.Equal(wantFirst) {
			t.Fatalf("reloaded at %v, want %v", got, wantFirst)
		}

		time.Sleep(2 * debounce)
		events <- fsnotify.Event{Name: path, Op: fsnotify.Create}
		synctest.Wait()
		wantNext := time.Now().Add(debounce)
		time.Sleep(debounce)
		synctest.Wait()
		if len(reloads) != 1 {
			t.Fatalf("reloaded %d more times, want one", len(reloads))
		}
		if got := <-reloads; !got.Equal(wantNext) {
			t.Fatalf("reloaded at %v, want %v", got, wantNext)
		}
	})
}
