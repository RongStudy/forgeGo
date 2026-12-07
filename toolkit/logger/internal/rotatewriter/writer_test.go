package rotatewriter

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"
)

func newTestWriter(t *testing.T, c Config) *Writer {
	t.Helper()
	if c.Filename == "" {
		c.Filename = filepath.Join(t.TempDir(), "app.log")
	}
	if c.MaxSize == 0 {
		c.MaxSize = 8
	}
	w, e := New(c)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}
func checkClose(t *testing.T, closer io.Closer) {
	t.Helper()
	if err := closer.Close(); err != nil {
		t.Errorf("close test resource: %v", err)
	}
}

func TestRotationRetentionCompression(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "gzip"}[compressed], func(t *testing.T) {
			w := newTestWriter(t, Config{MaxBackups: 2, Compress: compressed})
			for range 5 {
				if n, e := w.Write([]byte("12345678")); n != 8 || e != nil {
					t.Fatalf("write %d %v", n, e)
				}
			}
			files, e := w.backups()
			if e != nil || len(files) != 2 {
				t.Fatalf("retention %d %v", len(files), e)
			}
			for _, f := range files {
				if f.compressed != compressed {
					t.Fatal("compression mismatch")
				}
				var r io.ReadCloser
				var file *os.File
				if compressed {
					file, e = os.Open(f.path)
					if e != nil {
						t.Fatal(e)
					}
					r, e = gzip.NewReader(file)
				} else {
					r, e = os.Open(f.path)
				}
				if e != nil {
					t.Fatal(e)
				}
				b, e := io.ReadAll(r)
				_ = r.Close()
				if file != nil {
					_ = file.Close()
				}
				if e != nil || string(b) != "12345678" {
					t.Fatal("corrupt backup")
				}
			}
			if e := w.Close(); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestExpiryAndUnrelatedFiles(t *testing.T) {
	w := newTestWriter(t, Config{MaxAge: 1})
	now := time.Now().UTC()
	old := w.cfg.Filename + "." + now.Add(-48*time.Hour).Format(stampLayout) + ".000001"
	if e := os.WriteFile(old, []byte("old"), 0600); e != nil {
		t.Fatal(e)
	}
	unrelated := w.cfg.Filename + ".user-backup"
	if e := os.WriteFile(unrelated, []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		if _, e := w.Write([]byte("12345678")); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := os.Stat(old); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("expired file retained")
	}
	if _, e := os.Stat(unrelated); e != nil {
		t.Fatal("unrelated file removed")
	}
}
func TestMaintenanceFailureKeepsAppendAndReports(t *testing.T) {
	w := newTestWriter(t, Config{MaxBackups: 1})
	sentinel := errors.New("injected cleanup failure")
	w.remove = func(string) error { return sentinel }
	for range 4 {
		if n, e := w.Write([]byte("12345678")); n != 8 || e != nil {
			t.Fatalf("cleanup broke append %d %v", n, e)
		}
	}
	if e := w.MaintenanceError(); !errors.Is(e, sentinel) {
		t.Fatal(e)
	}
	if e := w.Close(); e != nil {
		t.Fatalf("already reported maintenance returned again: %v", e)
	}
	w2 := newTestWriter(t, Config{MaxBackups: 1})
	w2.remove = func(string) error { return sentinel }
	for range 3 {
		_, _ = w2.Write([]byte("12345678"))
	}
	if e := w2.Close(); !errors.Is(e, sentinel) {
		t.Fatalf("unreported maintenance lost: %v", e)
	}
}

func TestSlowMaintenanceReservesOnlyItsBackup(t *testing.T) {
	w := newTestWriter(t, Config{MaxBackups: 1})
	other := newTestWriter(t, Config{})
	writeRecord(t, w, "12345678")
	writeRecord(t, w, "abcdefgh")
	files, err := w.backups()
	if err != nil || len(files) != 1 {
		t.Fatalf("want one backup, got %v (%v)", files, err)
	}
	backup := files[0].path
	alias := filepath.Join(t.TempDir(), "alias.log")
	if err := os.Link(backup, alias); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}

	entered := make(chan string, 1)
	release := make(chan struct{})
	w.remove = func(path string) error {
		entered <- path
		<-release
		return os.Remove(path)
	}
	writeDone := make(chan error, 1)
	go func() {
		_, err := w.Write([]byte("ijklmnop"))
		writeDone <- err
	}()
	defer func() {
		close(release)
		if err := <-writeDone; err != nil {
			t.Error(err)
		}
	}()
	select {
	case path := <-entered:
		if path != backup {
			t.Fatalf("maintaining %s, want %s", path, backup)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not reach backup maintenance")
	}

	operations := make(chan error, 1)
	operationsDone := make(chan struct{})
	t.Cleanup(func() { <-operationsDone })
	go func() {
		defer close(operationsDone)
		if err := other.Close(); err != nil {
			operations <- err
			return
		}
		for _, path := range []string{backup, alias} {
			opened, err := New(Config{Filename: path, MaxSize: 8})
			if opened != nil {
				_ = opened.Close()
			}
			if !errors.Is(err, ErrOwned) {
				operations <- fmt.Errorf("open %s should return ErrOwned, got: %w", path, err)
				return
			}
		}
		operations <- nil
	}()
	select {
	case err := <-operations:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("independent writer operations blocked on backup maintenance")
	}
}

// A failed rollover (here: rename denied) is maintenance. The record must still
// be appended, the failure reported, and rotation must resume once possible.
func TestRotationFailureKeepsAppendAndRecovers(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permission denial is not reliable here")
	}
	dir := t.TempDir()
	w := newTestWriter(t, Config{Filename: filepath.Join(dir, "app.log"), MaxSize: 20})
	if n, e := w.Write([]byte("0123456789")); n != 10 || e != nil {
		t.Fatalf("first write %d %v", n, e)
	}
	if e := os.Chmod(dir, 0o500); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	for range 3 {
		if n, e := w.Write([]byte("abcdefghijk")); n != 11 || e != nil {
			t.Fatalf("failed rotation dropped a record: %d %v", n, e)
		}
	}
	if w.file == nil {
		t.Fatal("no active file after failed rotation")
	}
	if e := w.MaintenanceError(); e == nil {
		t.Fatal("rotation failure was not reported")
	}
	if e := os.Chmod(dir, 0o700); e != nil {
		t.Fatal(e)
	}
	if n, e := w.Write([]byte("lmnopqrstuv")); n != 11 || e != nil {
		t.Fatalf("write after recovery %d %v", n, e)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "app.log.*"))
	if len(matches) == 0 {
		t.Fatal("rotation did not resume after the failure cleared")
	}
	got := 0
	for _, name := range append(matches, filepath.Join(dir, "app.log")) {
		b, e := os.ReadFile(name)
		if e != nil {
			t.Fatal(e)
		}
		got += len(b)
	}
	if got != 10+3*11+11 {
		t.Fatalf("records lost: %d bytes", got)
	}
}

func TestCompressionFailurePreservesSource(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "backup")
	if e := os.WriteFile(source, []byte("valuable"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(source+".gz", 0700); e != nil {
		t.Fatal(e)
	}
	if e := compress(source); e == nil {
		t.Fatal("compression should fail")
	}
	b, e := os.ReadFile(source)
	if e != nil || string(b) != "valuable" {
		t.Fatal("source lost")
	}
	files, _ := filepath.Glob(source + ".gzip-*")
	if len(files) != 0 {
		t.Fatal("temporary files leaked")
	}
}
func TestCloseAndOwnership(t *testing.T) {
	w := newTestWriter(t, Config{})
	if _, e := New(w.cfg); !errors.Is(e, ErrOwned) {
		t.Fatal(e)
	}
	if _, e := w.Write([]byte("123456789")); !errors.Is(e, ErrTooLarge) {
		t.Fatal(e)
	}
	if e := w.Sync(); e != nil {
		t.Fatal(e)
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e := w.Write([]byte("x")); !errors.Is(e, ErrClosed) {
		t.Fatal(e)
	}
	if e := w.Sync(); !errors.Is(e, ErrClosed) {
		t.Fatal(e)
	}
	other, e := New(w.cfg)
	if e != nil {
		t.Fatal(e)
	}
	_ = other.Close()
}

func TestFileIdentityOwnership(t *testing.T) {
	t.Run("hard links and rotation", func(t *testing.T) {
		w := newTestWriter(t, Config{})
		alias := w.cfg.Filename + ".alias"
		if err := os.Link(w.cfg.Filename, alias); err != nil {
			t.Skipf("hard links unavailable: %v", err)
		}
		aliasCfg := w.cfg
		aliasCfg.Filename = alias
		if other, err := New(aliasCfg); !errors.Is(err, ErrOwned) {
			if other != nil {
				_ = other.Close()
			}
			t.Fatal("accepted a hard link to the active file", err)
		}
		for range 2 {
			if _, err := w.Write([]byte("12345678")); err != nil {
				t.Fatal(err)
			}
		}
		if other, err := New(aliasCfg); err != nil {
			t.Fatal("retained the old identity after rotation", err)
		} else {
			defer checkClose(t, other)
		}
		currentAlias := w.cfg.Filename + ".current"
		if err := os.Link(w.cfg.Filename, currentAlias); err != nil {
			t.Fatal(err)
		}
		aliasCfg.Filename = currentAlias
		if other, err := New(aliasCfg); !errors.Is(err, ErrOwned) {
			if other != nil {
				_ = other.Close()
			}
			t.Fatal("did not reserve the new identity", err)
		}
	})
	t.Run("case aliases", func(t *testing.T) {
		w := newTestWriter(t, Config{})
		alias := w.cfg
		alias.Filename = filepath.Join(filepath.Dir(w.cfg.Filename), strings.ToUpper(filepath.Base(w.cfg.Filename)))
		original, err := os.Stat(w.cfg.Filename)
		if err != nil {
			t.Fatal(err)
		}
		aliased, statErr := os.Stat(alias.Filename)
		other, openErr := New(alias)
		if other != nil {
			defer checkClose(t, other)
		}
		if statErr == nil && os.SameFile(original, aliased) {
			if !errors.Is(openErr, ErrOwned) {
				t.Fatal("accepted casing alias of the active file", openErr)
			}
		} else if openErr != nil {
			t.Fatal("rejected a distinct filename", openErr)
		}
	})
}

func TestCompressClosesAndRemovesSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.log")
	if err := os.WriteFile(path, []byte("previous record"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := compress(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("uncompressed backup remains", err)
	}
	if info, err := os.Stat(path + ".gz"); err != nil || info.Size() == 0 {
		t.Fatal("missing gzip backup", err)
	}
}
func TestConcurrencyAndRepeatedCreation(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	w := newTestWriter(t, Config{MaxSize: 1024, MaxBackups: 2, Compress: true})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				if _, e := w.Write([]byte("record\n")); e != nil {
					t.Error(e)
				}
			}
		})
	}
	wg.Wait()
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	for range 30 {
		next, e := New(w.cfg)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = next.Write([]byte("next\n")); e != nil {
			t.Fatal(e)
		}
		if e = next.Close(); e != nil {
			t.Fatal(e)
		}
	}
}
func TestInvalidConfigAndAppendExisting(t *testing.T) {
	for _, c := range []Config{{}, {Filename: "x", MaxSize: -1}, {Filename: "x", MaxSize: 1, MaxBackups: -1}} {
		if _, e := New(c); e == nil {
			t.Fatal("accepted invalid config")
		}
	}
	w := newTestWriter(t, Config{})
	_, _ = w.Write([]byte("1234"))
	_ = w.Close()
	next, e := New(w.cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer checkClose(t, next)
	_, e = next.Write([]byte("5678"))
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(w.cfg.Filename)
	if e != nil || strings.TrimSpace(string(b)) != "12345678" {
		t.Fatal("did not append")
	}
}
