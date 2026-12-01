// Package rotatewriter implements synchronous calendar and size-based file rotation.
// It starts no goroutines. A pathname has one owner per process; sharing files
// between processes is unsupported. Compression and retention run on rotation
// and on the first write when using a calendar filename.
package rotatewriter

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var (
	// ErrClosed is returned by Write after Close.
	ErrClosed = errors.New("rotating writer is closed")
	// ErrTooLarge rejects a record larger than an entire log file.
	ErrTooLarge = errors.New("log record exceeds maximum file size")
	// ErrOwned rejects a second owner of the same log file in this process.
	ErrOwned = errors.New("log file already has an owner")
	owners   = struct {
		sync.Mutex
		paths       map[string]*Writer
		files       map[string]os.FileInfo
		maintenance map[string]os.FileInfo
	}{
		paths:       make(map[string]*Writer),
		files:       make(map[string]os.FileInfo),
		maintenance: make(map[string]os.FileInfo),
	}
)

// Config sets file rotation limits. MaxSize is in bytes; MaxAge is in days.
// Zero MaxBackups/MaxAge means unlimited count/age respectively. Zero MaxSize
// disables size splitting when Filename contains a calendar placeholder.
type Config struct {
	Filename   string
	MaxSize    int64
	MaxBackups int
	MaxAge     int
	Compress   bool
	LocalTime  bool
}

// Writer owns an append-only active file. It must not be copied.
type Writer struct {
	mu                 sync.Mutex
	cfg                Config
	name               periodName
	period             string
	path               string
	file               *os.File
	size               int64
	closed             bool
	closeErr           error
	maintenance        error
	initialMaintenance bool
	failures           uint64
	sequence           uint64
	now                func() time.Time
	remove             func(string) error
}

// New opens a file immediately and reserves its canonical path until Close.
func New(cfg Config) (*Writer, error) { return newWriter(cfg, time.Now) }

func newWriter(cfg Config, now func() time.Time) (*Writer, error) {
	name, err := parsePeriodName(cfg.Filename)
	if err != nil {
		return nil, err
	}
	if cfg.Filename == "" || cfg.MaxSize < 0 || cfg.MaxSize == 0 && name.layout == "" || cfg.MaxBackups < 0 || cfg.MaxAge < 0 {
		return nil, errors.New("invalid rotating writer configuration")
	}
	path, err := filepath.Abs(cfg.Filename)
	if err != nil {
		return nil, fmt.Errorf("resolve log path: %w", err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("create log directory: %w", err)
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	path = filepath.Join(parent, filepath.Base(path))
	cfg.Filename = path
	w := &Writer{cfg: cfg, name: name, path: path, now: now, remove: os.Remove}
	if name.layout != "" {
		w.period = w.rotationTime().Format(name.layout)
		w.path = filepath.Join(parent, name.filename(w.period))
		w.initialMaintenance = true
	}
	owners.Lock()
	defer owners.Unlock()
	if owners.paths[cfg.Filename] != nil {
		return nil, ErrOwned
	}
	if err := w.openLocked(); err != nil {
		return nil, err
	}
	owners.paths[cfg.Filename] = w
	owners.paths[w.path] = w
	return w, nil
}

func (w *Writer) open() error {
	owners.Lock()
	defer owners.Unlock()
	return w.openLocked()
}

func (w *Writer) openLocked() error {
	f, info, err := w.openFileLocked(w.path)
	if err != nil {
		return err
	}
	owners.files[w.path] = info
	w.file, w.size = f, info.Size()
	return nil
}

func (w *Writer) openFileLocked(path string) (*os.File, os.FileInfo, error) {
	if owner := owners.paths[path]; owner != nil && owner != w {
		return nil, nil, ErrOwned
	}
	if owners.maintenance[path] != nil {
		return nil, nil, ErrOwned
	}
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, nil, errors.New("log destination is not a regular file")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, errors.New("log destination is not regular")
	}
	for openedPath, opened := range owners.files {
		if path != openedPath && os.SameFile(opened, info) {
			_ = f.Close()
			return nil, nil, ErrOwned
		}
	}
	for _, backup := range owners.maintenance {
		if os.SameFile(backup, info) {
			_ = f.Close()
			return nil, nil, ErrOwned
		}
	}
	return f, info, nil
}

// Write appends a whole record unless its size exceeds MaxSize. Maintenance
// failures are recorded separately and never turn a successful append into an error.
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, ErrClosed
	}
	if w.cfg.MaxSize > 0 && int64(len(p)) > w.cfg.MaxSize {
		return 0, ErrTooLarge
	}
	if len(p) == 0 {
		return 0, nil
	}
	var now time.Time
	maintain := w.initialMaintenance
	if w.name.layout != "" {
		now = w.rotationTime()
		period := now.Format(w.name.layout)
		// A clock rollback may revisit a compressed or expired period. Keep
		// the currently open period until the wall clock advances again.
		if period > w.period {
			if err := w.advance(period); err != nil {
				w.record(err)
			} else {
				maintain = true
			}
		}
	}
	if w.file == nil {
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	if w.cfg.MaxSize > 0 && int64(len(p)) > w.cfg.MaxSize-w.size {
		// Rotation is maintenance: a failure is recorded (and reported by Close or
		// MaintenanceError) but must not drop the record. Keep appending to the
		// current file, reopening it if the failed rotation left no active file.
		if w.name.layout == "" {
			now = w.rotationTime()
		}
		if err := w.rotate(now); err != nil {
			w.record(err)
			if w.file == nil {
				if err := w.open(); err != nil {
					return 0, err
				}
			}
		} else {
			maintain = true
		}
	}
	if maintain {
		w.initialMaintenance = false
		w.maintain(now)
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

// Sync flushes the active file without creating it again after Close.
func (w *Writer) Sync() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return ErrClosed
	}
	if w.file == nil {
		return nil
	}
	return w.file.Sync()
}

// MaintenanceError drains previously unreported maintenance failures.
func (w *Writer) MaintenanceError() error { w.mu.Lock(); defer w.mu.Unlock(); return w.drain() }
func (w *Writer) record(err error) {
	if err != nil {
		w.failures++
		if w.maintenance == nil {
			w.maintenance = err
		}
	}
}
func (w *Writer) drain() error {
	if w.maintenance == nil {
		return nil
	}
	err := fmt.Errorf("%d log maintenance failure(s): %w", w.failures, w.maintenance)
	w.maintenance = nil
	w.failures = 0
	return err
}
func (w *Writer) release() {
	owners.Lock()
	delete(owners.paths, w.cfg.Filename)
	delete(owners.paths, w.path)
	delete(owners.files, w.path)
	owners.Unlock()
}

// Close syncs/closes the file, releases ownership, and returns unreported
// maintenance errors. Repeated calls return the same result and do no I/O.
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return w.closeErr
	}
	w.closed = true
	var err error
	if w.file != nil {
		err = errors.Join(w.file.Sync(), w.file.Close())
		w.file = nil
	}
	w.closeErr = errors.Join(err, w.drain())
	w.release()
	return w.closeErr
}
