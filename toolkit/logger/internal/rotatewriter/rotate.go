package rotatewriter

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const stampLayout = "20060102T150405.000000000Z0700"

func (w *Writer) rotate(now time.Time) error {
	// A failed flush is reported but must not pin the writer to an oversized file:
	// the rename below still succeeds on a file whose Sync fails.
	if err := w.file.Sync(); err != nil {
		w.record(fmt.Errorf("sync before rotation: %w", err))
	}
	return w.rollover(now)
}

func (w *Writer) rotationTime() time.Time {
	if w.cfg.LocalTime {
		return w.now().In(time.Local)
	}
	return w.now().UTC()
}

func (w *Writer) maintain(now time.Time) {
	// Retention first avoids compressing files that will immediately be deleted.
	if w.cfg.MaxBackups > 0 || w.cfg.MaxAge > 0 {
		w.record(w.cleanup(now))
	}
	if w.cfg.Compress {
		w.record(w.compressBackups())
	}
}

func (w *Writer) advance(period string) error {
	path := filepath.Join(filepath.Dir(w.cfg.Filename), w.name.filename(period))
	owners.Lock()
	file, info, err := w.openFileLocked(path)
	if err == nil {
		owners.paths[path] = w
		owners.files[path] = info
	}
	owners.Unlock()
	if err != nil {
		return fmt.Errorf("open log period: %w", err)
	}
	// Both paths remain reserved while the previous file is flushed.
	if w.file != nil {
		w.record(errors.Join(w.file.Sync(), w.file.Close()))
	}
	owners.Lock()
	delete(owners.paths, w.path)
	delete(owners.files, w.path)
	owners.Unlock()
	w.path, w.period, w.file, w.size = path, period, file, info.Size()
	return nil
}

func (w *Writer) rollover(now time.Time) error {
	if err := w.file.Close(); err != nil {
		w.file = nil
		return err
	}
	w.file = nil
	// Hold the ownership registry over rename and reopen so an alias cannot
	// claim the active path during the interval when it does not exist.
	owners.Lock()
	defer owners.Unlock()
	var backup string
	for {
		w.sequence++
		backup = fmt.Sprintf("%s.%s.%06d", w.path, now.Format(stampLayout), w.sequence)
		if owners.paths[backup] != nil || owners.maintenance[backup] != nil {
			continue
		}
		_, a := os.Lstat(backup)
		_, b := os.Lstat(backup + ".gz")
		if os.IsNotExist(a) && os.IsNotExist(b) {
			break
		}
		if a != nil && !os.IsNotExist(a) {
			return a
		}
		if b != nil && !os.IsNotExist(b) {
			return b
		}
	}
	if err := os.Rename(w.path, backup); err != nil {
		return errors.Join(err, w.openLocked())
	}
	delete(owners.files, w.path)
	return w.openLocked()
}

// parseBackup only recognizes this writer's exact timestamp/sequence suffix.
func parseBackup(s string) (time.Time, bool) {
	i := strings.LastIndexByte(s, '.')
	if i < 0 || len(s[i+1:]) < 6 {
		return time.Time{}, false
	}
	if _, err := strconv.ParseUint(s[i+1:], 10, 64); err != nil {
		return time.Time{}, false
	}
	t, err := time.Parse(stampLayout, s[:i])
	return t, err == nil
}
