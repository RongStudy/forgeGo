//go:build dev

package dev

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

const defaultDebounce = 300 * time.Millisecond

type targets struct {
	files, dirs, fileParents map[string]bool
	namedDirs                map[string]bool
	watched                  map[string]os.FileInfo
	recursive                bool
}

type watchSubscriptions interface {
	Add(string) error
	Remove(string) error
	WatchList() []string
}

// Watch starts a cancellable, standalone TOML watcher. It watches parents of
// explicitly named files to detect atomic replacement. A file target may be
// missing, but an existing target must be a regular file. The caller must
// validate initial configuration before invoking Watch and own its Close lifecycle.
func Watch(ctx context.Context, opts WatchOptions, reload ReloadFunc) (*Watcher, error) {
	return watch(ctx, opts, reload, false)
}

func watch(ctx context.Context, opts WatchOptions, reload ReloadFunc, reconcile bool) (*Watcher, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if reload == nil || len(opts.Files)+len(opts.Dirs)+len(opts.namedDirs) == 0 || opts.Debounce < 0 {
		return nil, errors.New("invalid TOML watcher options")
	}
	if opts.Debounce == 0 {
		opts.Debounce = defaultDebounce
	}
	if opts.OnError == nil {
		log := slog.New(slog.NewTextHandler(os.Stderr, nil))
		opts.OnError = func(err error) { log.Warn("configuration watcher error", "error", err.Error()) }
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("open filesystem watcher: %w", err)
	}
	t := targets{files: make(map[string]bool), dirs: make(map[string]bool), fileParents: make(map[string]bool), watched: make(map[string]os.FileInfo), recursive: opts.Recursive, namedDirs: map[string]bool{}}
	if err := t.setup(w, opts); err != nil {
		return nil, errors.Join(err, w.Close())
	}
	var baseline map[string]os.FileInfo
	if needsReconciliation() {
		baseline, err = t.snapshot(w)
		if err != nil {
			return nil, errors.Join(err, w.Close())
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var closeErr error
	go func() {
		defer close(done)
		defer func() { closeErr = w.Close() }()
		defer cancel()
		t.run(ctx, w, w.Events, w.Errors, opts, reload, reconcile, baseline)
	}()
	return &Watcher{done: done, stop: func(ctx context.Context) error {
		cancel()
		select {
		case <-done:
			return closeErr
		default:
		}
		select {
		case <-done:
			return closeErr
		case <-ctx.Done():
			return ctx.Err()
		}
	}}, nil
}

func (t *targets) setup(w *fsnotify.Watcher, opts WatchOptions) error {
	for _, name := range opts.Files {
		if !tomlPath(name) {
			return errors.New("watch file must be a non-hidden .toml file")
		}
		path, err := absolute(name)
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("check watch file: %w", err)
		}
		if err == nil && !info.Mode().IsRegular() {
			return fmt.Errorf("watch target is not a regular file: %s", path)
		}
		t.files[path] = true
		parent := filepath.Dir(path)
		t.fileParents[parent] = true
		if err := t.add(w, filepath.Dir(parent)); err != nil {
			return err
		}
		if err := t.add(w, parent); err != nil {
			return err
		}
	}
	for _, name := range opts.Dirs {
		path, err := absolute(name)
		if err != nil {
			return err
		}
		t.dirs[path] = true
		if err := t.add(w, filepath.Dir(path)); err != nil {
			return err
		}
		if err := t.addTree(w, path); err != nil {
			return err
		}
	}
	for _, dir := range opts.namedDirs {
		t.namedDirs[dir] = true
		if err := t.addNamed(w, dir); err != nil {
			return err
		}
	}
	return nil
}

func (t *targets) addNamed(w watchSubscriptions, dir string) error {
	parent := filepath.Dir(dir)
	root := filepath.Dir(parent)
	for _, p := range []string{root, parent, dir} {
		info, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			break
		}
		if err := t.add(w, p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func absolute(name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", errors.New("empty watcher path")
	}
	return filepath.Abs(name)
}
func tomlPath(name string) bool {
	base := filepath.Base(name)
	return !strings.HasPrefix(base, ".") && filepath.Ext(base) == ".toml"
}
func (t *targets) add(w watchSubscriptions, path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("watch target is not a directory: %s", path)
	}
	if old := t.watched[path]; old != nil {
		if os.SameFile(old, info) {
			return nil
		}
		t.forget(w, path)
	}
	if err := w.Add(path); err != nil {
		return fmt.Errorf("watch configuration directory: %w", err)
	}
	t.watched[path] = info
	return nil
}
func (t *targets) addTree(w watchSubscriptions, path string) error {
	if !t.recursive {
		return t.add(w, path)
	}
	return filepath.WalkDir(path, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == path {
			return t.add(w, name)
		}
		if !d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		return t.add(w, name)
	})
}
func below(path, root string) bool {
	if path == root {
		return true
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (t *targets) directoryTarget(path string) bool {
	for root := range t.dirs {
		if path == root || t.recursive && below(path, root) {
			return true
		}
	}
	return false
}
func (t *targets) fileTarget(path string) bool {
	if t.namedDirs[filepath.Dir(path)] && strings.EqualFold(filepath.Ext(path), ".toml") {
		return true
	}
	if !tomlPath(path) {
		return false
	}
	return t.files[path] || t.directoryTarget(filepath.Dir(path))
}
func (t *targets) forget(w watchSubscriptions, path string) {
	for dir := range t.watched {
		if below(dir, path) {
			delete(t.watched, dir)
			_ = w.Remove(dir)
		}
	}
}
func (t *targets) event(w watchSubscriptions, e fsnotify.Event) (bool, error) {
	if e.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename|fsnotify.Remove) == 0 {
		return false, nil
	}
	path := filepath.Clean(e.Name)
	removed := e.Op&(fsnotify.Rename|fsnotify.Remove) != 0 && t.watched[path] != nil
	if removed {
		// A queued removal can arrive after a new inode has already been
		// registered for this path. Do not drop the new watch in that case.
		if info, err := os.Lstat(path); err != nil || !os.SameFile(t.watched[path], info) {
			t.forget(w, path)
		}
	}
	for dir := range t.namedDirs {
		if path == dir || path == filepath.Dir(dir) {
			return true, t.addNamed(w, dir)
		}
		if path == filepath.Join(filepath.Dir(dir), "httpclient.toml") {
			return true, nil
		}
	}
	// Re-register created directory targets (including dynamically created
	// recursive subdirs); creation may already contain changed TOML files.
	directory := t.directoryTarget(path) && (t.dirs[path] || !strings.HasPrefix(filepath.Base(path), "."))
	if (removed || e.Op&fsnotify.Create != 0) && (directory || t.fileParents[path]) {
		info, err := os.Lstat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return true, err
		}
		if err == nil && info.IsDir() {
			if directory {
				return true, t.addTree(w, path)
			}
			return true, t.add(w, path)
		}
	}
	return removed || t.fileTarget(path), nil
}

func (t *targets) run(ctx context.Context, w watchSubscriptions, events <-chan fsnotify.Event, watchErrors <-chan error, opts WatchOptions, reload ReloadFunc, reconcile bool, baseline map[string]os.FileInfo) {
	var timer *time.Timer
	var elapsed <-chan time.Time
	schedule := func() {
		if timer == nil {
			timer = time.NewTimer(opts.Debounce)
		} else {
			timer.Reset(opts.Debounce)
		}
		elapsed = timer.C
	}
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	if reconcile {
		schedule()
	}
	var checks <-chan time.Time
	if baseline != nil {
		ticker := time.NewTicker(175 * time.Millisecond)
		defer ticker.Stop()
		checks = ticker.C
	}
	// The reconciliation ticker re-runs snapshot every 175ms, so a persistent
	// failure (such as an unreadable directory) is reported once per distinct
	// message instead of on every tick.
	var lastSnapshotErr string
	refresh := func() bool {
		if baseline == nil {
			return false
		}
		next, err := t.snapshot(w)
		if err != nil {
			if msg := err.Error(); msg != lastSnapshotErr {
				lastSnapshotErr = msg
				opts.OnError(err)
			}
			return false
		}
		lastSnapshotErr = ""
		changed := different(baseline, next)
		baseline = next
		return changed
	}
	for {
		select {
		case <-ctx.Done():
			return
		case err, ok := <-watchErrors:
			if !ok {
				return
			}
			opts.OnError(err)
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				next, err := t.reconcileSubscriptions(w)
				if err != nil {
					opts.OnError(err)
				} else if baseline != nil {
					baseline = next
				}
				schedule()
			}
		case <-checks:
			if refresh() {
				schedule()
			}
		case e, ok := <-events:
			if !ok {
				return
			}
			matched, err := t.event(w, e)
			if err != nil {
				opts.OnError(err)
			}
			if baseline != nil {
				if refresh() {
					schedule()
				}
			} else if matched {
				schedule()
			}
		case <-elapsed:
			elapsed = nil
			if ctx.Err() != nil {
				return
			}
			// kqueue can miss the final replacement in a burst. Check it
			// before reloading so a later tick does not reload it again.
			if refresh() {
				schedule()
				continue
			}
			if err := reload(ctx); err != nil && ctx.Err() == nil {
				opts.OnError(err)
			}
		}
	}
}

// kqueue reports inode events and fsnotify synthesizes directory child events.
// Back-to-back atomic renames can lose the replacement notification. Only on
// those platforms, reconcile target fingerprints alongside native events.
func needsReconciliation() bool {
	switch runtime.GOOS {
	case "darwin", "freebsd", "netbsd", "openbsd", "dragonfly":
		return true
	}
	return false
}

func (t *targets) reconcileSubscriptions(w watchSubscriptions) (map[string]os.FileInfo, error) {
	registered := make(map[string]bool)
	for _, dir := range w.WatchList() {
		registered[dir] = true
	}
	for dir, before := range t.watched {
		if !registered[dir] {
			delete(t.watched, dir)
			continue
		}
		if info, err := os.Lstat(dir); err == nil && !os.SameFile(before, info) || errors.Is(err, os.ErrNotExist) {
			t.forget(w, dir)
		}
	}
	// Restore the enclosing watches as well as the target directories. The
	// enclosing directory makes subsequent replacement events observable.
	for _, set := range []map[string]bool{t.dirs, t.fileParents} {
		for dir := range set {
			if err := t.add(w, filepath.Dir(dir)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
	}
	return t.snapshot(w)
}

func (t *targets) snapshot(w watchSubscriptions) (map[string]os.FileInfo, error) {
	values := make(map[string]os.FileInfo)
	observe := func(path string) error {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() || info.IsDir() {
			values[path] = info
		}
		return nil
	}
	for dir := range t.namedDirs {
		if err := t.addNamed(w, dir); err != nil {
			return nil, err
		}
		parent := filepath.Dir(dir)
		for _, p := range []string{dir, parent, filepath.Join(parent, "httpclient.toml")} {
			if err := observe(p); err != nil {
				return nil, err
			}
		}
		if info := values[dir]; info != nil && info.IsDir() {
			entries, err := os.ReadDir(dir)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			for _, e := range entries {
				if strings.EqualFold(filepath.Ext(e.Name()), ".toml") {
					if err := observe(filepath.Join(dir, e.Name())); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	for path := range t.files {
		if err := observe(path); err != nil {
			return nil, err
		}
	}
	for dir := range t.fileParents {
		if err := observe(dir); err != nil {
			return nil, err
		}
		if info := values[dir]; info != nil && info.IsDir() {
			if err := t.add(w, dir); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
	}
	var scan func(string) error
	scan = func(dir string) error {
		if err := observe(dir); err != nil {
			return err
		}
		if info := values[dir]; info == nil || !info.IsDir() {
			return nil
		}
		if err := t.add(w, dir); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			if entry.IsDir() {
				if t.recursive {
					if err := scan(path); err != nil {
						return err
					}
				}
			} else if tomlPath(path) {
				if err := observe(path); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for dir := range t.dirs {
		if err := scan(dir); err != nil {
			return nil, err
		}
	}
	return values, nil
}

func different(old, next map[string]os.FileInfo) bool {
	if len(old) != len(next) {
		return true
	}
	for path, info := range next {
		prev := old[path]
		if prev == nil || !os.SameFile(prev, info) || !info.IsDir() && (prev.Size() != info.Size() || !prev.ModTime().Equal(info.ModTime())) {
			return true
		}
	}
	return false
}
