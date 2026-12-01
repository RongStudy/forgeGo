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
	path        string
	period      string
	stamp       time.Time
	wholePeriod bool
	compressed  bool
}

func (w *Writer) backups() ([]backupFile, error) {
	entries, err := os.ReadDir(filepath.Dir(w.cfg.Filename))
	if err != nil {
		return nil, err
	}
	var files []backupFile
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if file, ok := w.backup(e.Name()); ok {
			files = append(files, file)
		}
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].period != files[j].period {
			return files[i].period > files[j].period
		}
		if files[i].wholePeriod != files[j].wholePeriod {
			return files[i].wholePeriod // The active file was written after its size shards.
		}
		if files[i].stamp.Equal(files[j].stamp) {
			return files[i].path > files[j].path
		}
		return files[i].stamp.After(files[j].stamp)
	})
	return files, nil
}

func (w *Writer) backup(name string) (backupFile, bool) {
	path := filepath.Join(filepath.Dir(w.cfg.Filename), name)
	if w.name.layout == "" {
		suffix, ok := strings.CutPrefix(name, filepath.Base(w.path)+".")
		if !ok {
			return backupFile{}, false
		}
		plain, gz := strings.CutSuffix(suffix, ".gz")
		stamp, ok := parseBackup(plain)
		return backupFile{path: path, stamp: stamp, compressed: gz}, ok
	}
	plain, gz := strings.CutSuffix(name, ".gz")
	if gz {
		if file, ok := w.calendarBackup(path, plain, true); ok {
			return file, true
		}
	}
	return w.calendarBackup(path, name, false)
}

func (w *Writer) calendarBackup(path, name string, compressed bool) (backupFile, bool) {
	period, shard, ok := w.name.match(name)
	if !ok || period > w.period || period == w.period && shard == "" {
		return backupFile{}, false
	}
	file := backupFile{path: path, period: period, compressed: compressed}
	if shard == "" {
		file.wholePeriod = true
		loc := time.UTC
		if w.cfg.LocalTime {
			loc = time.Local
		}
		file.stamp = w.name.end(period, loc)
		return file, true
	}
	file.stamp, ok = parseBackup(shard)
	return file, ok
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
		// Only files eligible for maintenance count toward retention. An
		// active writer (including a hard link) does not use a backup slot.
		if err := maintainBackup(file.path, func(path string) error {
			if expired || w.cfg.MaxBackups > 0 && kept >= w.cfg.MaxBackups {
				return w.remove(path)
			}
			kept++
			return nil
		}); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Protect maintenance from other writers that opened a matching filename
// directly or via a hard link. Recheck after scanning the directory.
func maintainBackup(path string, action func(string) error) error {
	reserved, err := reserveBackup(path)
	if err != nil || !reserved {
		return err
	}
	defer func() {
		owners.Lock()
		delete(owners.maintenance, path)
		owners.Unlock()
	}()
	return action(path)
}

func reserveBackup(path string) (bool, error) {
	owners.Lock()
	defer owners.Unlock()
	if owners.paths[path] != nil || owners.maintenance[path] != nil {
		return false, nil
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	for _, active := range owners.files {
		if os.SameFile(active, info) {
			return false, nil
		}
	}
	for _, backup := range owners.maintenance {
		if os.SameFile(backup, info) {
			return false, nil
		}
	}
	owners.maintenance[path] = info
	return true, nil
}
