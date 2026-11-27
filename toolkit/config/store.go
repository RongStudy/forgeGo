package config

import (
	"context"
	"reflect"
	"sync"
)

// PreparedChange owns a prepared reload. Commit must not fail; all fallible work
// belongs in PrepareReload. Rollback releases prepared resources. Neither method
// may call methods on the same Store; Commit runs inside its publication lock.
type PreparedChange interface {
	Commit()
	Rollback()
}

// ReloadParticipant prepares a change without mutating live resources. On error
// it must clean up resources it created itself; a successful return transfers
// ownership of the non-nil PreparedChange to the Store.
// PrepareReload may read Current but must not call Replace or Reload on the same Store.
type ReloadParticipant interface {
	PrepareReload(context.Context, *Snapshot, *Snapshot) (PreparedChange, error)
}

// Store publishes validated snapshots and coordinates synchronous reloads. It
// starts no background work. Construct it with NewStore; it must not be copied.
// Readers keep seeing the old snapshot throughout Prepare; publication and
// infallible Commits exclude Current readers. Retained old snapshots stay valid.
type Store struct {
	reloadMu sync.Mutex
	mu       sync.RWMutex
	current  *Snapshot
}

// NewStore creates a store with an already validated initial snapshot.
func NewStore(initial *Snapshot) (*Store, error) {
	initial = copySnapshot(initial)
	if !validated(initial) {
		return nil, ErrSnapshot
	}
	return &Store{current: initial}, nil
}

// Current returns an independent handle to the current immutable snapshot.
// Compare versions rather than pointer identities to detect publication.
func (s *Store) Current() *Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return copySnapshot(s.current)
}

// Replace publishes a newer snapshot from the same Loader and environment.
// Use Reload instead if modules must coordinate configuration/resource changes.
func (s *Store) Replace(next *Snapshot) error {
	next = copySnapshot(next)
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := replacement(s.current, next); err != nil {
		return err
	}
	s.current = next
	return nil
}

// Reload prepares participants in order, rolls back in reverse on failure or
// cancellation, then commits and publishes without exposing a partial snapshot.
// Participants must honor ctx. Versions may have gaps after failed transactions.
// This does not make independent resource reads a multi-object transaction;
// components that need that guarantee must expose their own consistent handle.
func (s *Store) Reload(ctx context.Context, next *Snapshot, participants ...ReloadParticipant) error {
	next = copySnapshot(next)
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	old := s.Current()
	if err := replacement(old, next); err != nil {
		return err
	}
	for _, participant := range participants {
		if nilInterface(participant) {
			return failure(ErrReload, "reload participant", "", nil)
		}
	}
	changes := make([]PreparedChange, 0, len(participants))
	rollback := func() {
		for i := len(changes) - 1; i >= 0; i-- {
			changes[i].Rollback()
		}
	}
	for _, participant := range participants {
		if err := ctx.Err(); err != nil {
			rollback()
			return err
		}
		change, err := participant.PrepareReload(ctx, copySnapshot(old), copySnapshot(next))
		if err != nil {
			rollback()
			return failure(ErrReload, "reload participant", "", err)
		}
		if nilInterface(change) {
			rollback()
			return failure(ErrReload, "prepared change", "", nil)
		}
		changes = append(changes, change)
	}
	if err := ctx.Err(); err != nil {
		rollback()
		return err
	}
	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		rollback()
		return err
	}
	defer s.mu.Unlock()
	for _, change := range changes {
		change.Commit()
	}
	s.current = next
	return nil
}

func validated(s *Snapshot) bool {
	return s != nil && s.owner != nil && s.ready != nil && s.ready.Load() && s.version > 0 && len(s.data) > 0
}

func replacement(old, next *Snapshot) error {
	if !validated(old) || !validated(next) || next.owner != old.owner || next.environment != old.environment {
		return ErrSnapshot
	}
	if next.version <= old.version {
		return ErrStaleSnapshot
	}
	return nil
}

func nilInterface(value any) bool {
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return v.IsNil()
	}
	return false
}
