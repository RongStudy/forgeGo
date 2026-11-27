package rotatewriter

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const stampLayout = "20060102T150405.000000000Z0700"

func (w *Writer) rotate() error {
	// A failed flush is reported but must not pin the writer to an oversized file:
	// the rename below still succeeds on a file whose Sync fails.
	if err := w.file.Sync(); err != nil {
		w.record(fmt.Errorf("sync before rotation: %w", err))
	}
	now := w.now()
	if !w.cfg.LocalTime {
		now = now.UTC()
	}
	if err := w.rollover(now); err != nil {
		return err
	}
	// Retention first avoids compressing files that will immediately be deleted.
	w.record(w.cleanup(now))
	if w.cfg.Compress {
		w.record(w.compressBackups())
	}
	return nil
}

func (w *Writer) rollover(now time.Time) error {
	// Hold the ownership registry over rename and reopen so an alias cannot
	// claim the active path during the interval when it does not exist.
	owners.Lock()
	defer owners.Unlock()
	if err := w.file.Close(); err != nil {
		w.file = nil
		return err
	}
	w.file = nil
	var backup string
	for {
		w.sequence++
		backup = fmt.Sprintf("%s.%s.%06d", w.cfg.Filename, now.Format(stampLayout), w.sequence)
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
	if err := os.Rename(w.cfg.Filename, backup); err != nil {
		return errors.Join(err, w.openLocked())
	}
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
