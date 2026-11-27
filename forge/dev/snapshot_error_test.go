//go:build dev

package dev

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// A persistent snapshot failure (for example an unreadable config directory)
// must be reported once, not on every reconciliation tick.
func TestPersistentSnapshotErrorIsReportedOnce(t *testing.T) {
	if !needsReconciliation() || os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("reconciliation ticker or permission checks unavailable")
	}
	root := filepath.Join(t.TempDir(), "config")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	var errs atomic.Int32
	w, err := Watch(context.Background(), WatchOptions{Dirs: []string{root}, OnError: func(error) { errs.Add(1) }}, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o700); _ = w.Close() })
	if err := os.Chmod(root, 0); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	if n := errs.Load(); n > 1 {
		t.Fatalf("same snapshot error reported %d times in 1.2s", n)
	}
}
