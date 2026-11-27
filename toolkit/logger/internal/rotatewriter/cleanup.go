package rotatewriter

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type backupFile struct {
	path       string
	stamp      time.Time
	compressed bool
}

func (w *Writer) backups() ([]backupFile, error) {
	entries, err := os.ReadDir(filepath.Dir(w.cfg.Filename))
	if err != nil {
		return nil, err
	}
	prefix := filepath.Base(w.cfg.Filename) + "."
	var files []backupFile
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		suffix := strings.TrimPrefix(e.Name(), prefix)
		gz := strings.HasSuffix(suffix, ".gz")
		suffix = strings.TrimSuffix(suffix, ".gz")
		if stamp, ok := parseBackup(suffix); ok {
			files = append(files, backupFile{filepath.Join(filepath.Dir(w.cfg.Filename), e.Name()), stamp, gz})
		}
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].stamp.Equal(files[j].stamp) {
			return files[i].path > files[j].path
		}
		return files[i].stamp.After(files[j].stamp)
	})
	return files, nil
}

func (w *Writer) cleanup(now time.Time) error {
	files, err := w.backups()
	if err != nil {
		return err
	}
	var errs []error
	kept := 0
	for _, file := range files {
		expired := w.cfg.MaxAge > 0 && file.stamp.Before(now.AddDate(0, 0, -w.cfg.MaxAge))
		excess := w.cfg.MaxBackups > 0 && kept >= w.cfg.MaxBackups
		if expired || excess {
			if err := w.remove(file.path); err != nil {
				errs = append(errs, err)
			}
		} else {
			kept++
		}
	}
	return errors.Join(errs...)
}
