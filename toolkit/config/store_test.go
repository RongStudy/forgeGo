package config_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/RongStudy/forgeGo/toolkit/config"
)

type participant struct {
	prepare func(context.Context, *config.Snapshot, *config.Snapshot) (config.PreparedChange, error)
}

func (p *participant) PrepareReload(ctx context.Context, old, next *config.Snapshot) (config.PreparedChange, error) {
	return p.prepare(ctx, old, next)
}

type prepared struct {
	commit   func()
	rollback func()
}

func (p *prepared) Commit()   { p.commit() }
func (p *prepared) Rollback() { p.rollback() }

func newStore(t *testing.T, initial *config.Snapshot) *config.Store {
	t.Helper()
	store, err := config.NewStore(initial)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestStoreReplacementRules(t *testing.T) {
	l, opts := newLoader(t), options(t)
	first := load(t, l, opts)
	store := newStore(t, first)
	for _, candidate := range []*config.Snapshot{nil, {}} {
		if _, err := config.NewStore(candidate); !errors.Is(err, config.ErrSnapshot) {
			t.Fatalf("invalid initial snapshot: %v", err)
		}
		if err := store.Replace(candidate); !errors.Is(err, config.ErrSnapshot) {
			t.Fatalf("invalid replacement: %v", err)
		}
	}
	if err := store.Replace(first); !errors.Is(err, config.ErrStaleSnapshot) {
		t.Fatal(err)
	}
	otherLoader := load(t, newLoader(t), opts)
	if err := store.Replace(otherLoader); !errors.Is(err, config.ErrSnapshot) {
		t.Fatalf("accepted unrelated loader: %v", err)
	}
	opts.Environment = config.Production
	otherEnv := load(t, l, opts)
	if err := store.Replace(otherEnv); !errors.Is(err, config.ErrSnapshot) {
		t.Fatalf("accepted unrelated environment: %v", err)
	}
	opts.Environment = config.Test
	next := load(t, l, opts)
	if err := store.Replace(next); err != nil || store.Current().Version() != next.Version() {
		t.Fatalf("replacement failed: %v", err)
	}
	if err := store.Replace(first); !errors.Is(err, config.ErrStaleSnapshot) {
		t.Fatal("allowed version rollback")
	}
}

func TestReloadRollbackAndCommit(t *testing.T) {
	l, opts := newLoader(t), options(t)
	first := load(t, l, opts)
	store := newStore(t, first)
	opts.Overrides = map[string]any{"app": map[string]any{"name": "next"}}
	next := load(t, l, opts)
	var events []string
	makeParticipant := func(name string) *participant {
		return &participant{prepare: func(ctx context.Context, old, candidate *config.Snapshot) (config.PreparedChange, error) {
			if old.Version() != first.Version() || candidate.Version() != next.Version() || store.Current().Version() != first.Version() {
				t.Fatal("published before Prepare completed")
			}
			events = append(events, "prepare:"+name)
			return &prepared{
				commit:   func() { events = append(events, "commit:"+name) },
				rollback: func() { events = append(events, "rollback:"+name) },
			}, nil
		}}
	}
	one, two := makeParticipant("one"), makeParticipant("two")
	underlying := errors.New("sensitive-prepare-failure")
	fail := &participant{prepare: func(context.Context, *config.Snapshot, *config.Snapshot) (config.PreparedChange, error) {
		events = append(events, "prepare:fail")
		return nil, underlying
	}}
	err := store.Reload(context.Background(), next, one, two, fail)
	want := []string{"prepare:one", "prepare:two", "prepare:fail", "rollback:two", "rollback:one"}
	if !errors.Is(err, config.ErrReload) || !errors.Is(err, underlying) || !reflect.DeepEqual(events, want) || store.Current().Version() != first.Version() {
		t.Fatalf("rollback mismatch: %v / %v", err, events)
	}
	if strings.Contains(fmt.Sprintf("%+v", err), "sensitive-prepare-failure") {
		t.Fatal("participant error was not redacted")
	}
	events = nil
	if err := store.Reload(context.Background(), next, one, two); err != nil {
		t.Fatal(err)
	}
	want = []string{"prepare:one", "prepare:two", "commit:one", "commit:two"}
	if !reflect.DeepEqual(events, want) || store.Current().Version() != next.Version() || decodeApp(t, first).Name != "defaults" {
		t.Fatal("commit order or immutable old state violated")
	}
	if err := store.Reload(context.Background(), next); !errors.Is(err, config.ErrStaleSnapshot) {
		t.Fatal("repeated reload was not rejected")
	}
}

func TestReloadCancellation(t *testing.T) {
	for _, when := range []string{"before", "between", "after-last"} {
		t.Run(when, func(t *testing.T) {
			l, opts := newLoader(t), options(t)
			old := load(t, l, opts)
			store := newStore(t, old)
			next := load(t, l, opts)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var events []string
			first := &participant{prepare: func(context.Context, *config.Snapshot, *config.Snapshot) (config.PreparedChange, error) {
				events = append(events, "prepare")
				cancel()
				return &prepared{
					commit:   func() { t.Error("committed cancelled transaction") },
					rollback: func() { events = append(events, "rollback") },
				}, nil
			}}
			participants := []config.ReloadParticipant{first}
			if when == "before" {
				cancel()
			}
			if when == "between" {
				participants = append(participants, &participant{prepare: func(context.Context, *config.Snapshot, *config.Snapshot) (config.PreparedChange, error) {
					t.Error("prepared after cancellation")
					return nil, nil
				}})
			}
			if err := store.Reload(ctx, next, participants...); !errors.Is(err, context.Canceled) || store.Current().Version() != old.Version() {
				t.Fatalf("cancel not preserved: %v", err)
			}
			if when != "before" && !reflect.DeepEqual(events, []string{"prepare", "rollback"}) {
				t.Fatalf("cancel leaked resources: %v", events)
			}
		})
	}
}

func TestNilReloadParticipantsAndChanges(t *testing.T) {
	l, opts := newLoader(t), options(t)
	old := load(t, l, opts)
	next := load(t, l, opts)
	store := newStore(t, old)
	var nilParticipant *participant
	for _, candidate := range []config.ReloadParticipant{nil, nilParticipant} {
		if err := store.Reload(context.Background(), next, candidate); !errors.Is(err, config.ErrReload) {
			t.Fatalf("nil participant not rejected: %v", err)
		}
	}
	for _, change := range []config.PreparedChange{nil, (*prepared)(nil)} {
		rolledBack := false
		one := &participant{prepare: func(context.Context, *config.Snapshot, *config.Snapshot) (config.PreparedChange, error) {
			return &prepared{commit: func() { t.Error("committed bad transaction") }, rollback: func() { rolledBack = true }}, nil
		}}
		two := &participant{prepare: func(context.Context, *config.Snapshot, *config.Snapshot) (config.PreparedChange, error) {
			return change, nil
		}}
		if err := store.Reload(context.Background(), next, one, two); !errors.Is(err, config.ErrReload) || !rolledBack || store.Current().Version() != old.Version() {
			t.Fatalf("bad change leaked resources: %v", err)
		}
	}
}

func TestFailedLoadKeepsStoreAndVersion(t *testing.T) {
	l, opts := newLoader(t), options(t)
	file := writeFile(t, opts.BaseDir, "test/app.toml", "[app]\nname='valid'\n")
	old := load(t, l, opts)
	store := newStore(t, old)
	writeFile(t, opts.BaseDir, "test/app.toml", "[app]\nname=\"broken\n")
	if next, err := l.Load(context.Background(), opts); err == nil || next != nil || store.Current().Version() != old.Version() {
		t.Fatal("failed parse changed active snapshot")
	}
	writeFile(t, opts.BaseDir, "test/app.toml", "[app]\nname='repaired'\n")
	next := load(t, l, opts)
	if err := store.Reload(context.Background(), next); err != nil || next.Version() != old.Version()+1 || next.Files()[0] != file {
		t.Fatalf("recovery failed: %v", err)
	}
}

func TestSnapshotHandlesDoNotAliasPublication(t *testing.T) {
	l := newLoader(t, func(_ context.Context, candidate *config.Snapshot) error {
		*candidate = config.Snapshot{}
		return nil
	})
	opts := options(t)
	initial := load(t, l, opts)
	store := newStore(t, initial)
	*initial = config.Snapshot{}
	*store.Current() = config.Snapshot{}
	if s := store.Current(); s.Version() != 1 || decodeApp(t, s).Name != "defaults" {
		t.Fatal("published initial snapshot was modified", s)
	}
	opts.Overrides = map[string]any{"app": map[string]any{"name": "next"}}
	next := load(t, l, opts)
	one := &participant{prepare: func(_ context.Context, old, next *config.Snapshot) (config.PreparedChange, error) {
		*old, *next = config.Snapshot{}, config.Snapshot{}
		return &prepared{commit: func() {}, rollback: func() {}}, nil
	}}
	two := &participant{prepare: func(_ context.Context, old, next *config.Snapshot) (config.PreparedChange, error) {
		if old.Version() != 1 || next.Version() != 2 || decodeApp(t, next).Name != "next" {
			t.Fatal("previous participant changed snapshots")
		}
		return &prepared{commit: func() {}, rollback: func() {}}, nil
	}}
	if err := store.Reload(t.Context(), next, one, two); err != nil {
		t.Fatal(err)
	}
	*next = config.Snapshot{}
	if s := store.Current(); s.Version() != 2 || decodeApp(t, s).Name != "next" {
		t.Fatal("published reload was modified", s)
	}
	last := load(t, l, opts)
	if err := store.Replace(last); err != nil {
		t.Fatal(err)
	}
	*last = config.Snapshot{}
	if store.Current().Version() != 3 {
		t.Fatal("published replacement was modified")
	}
}

func TestConcurrentStoreReadersAndReloads(t *testing.T) {
	l, opts := newLoader(t), options(t)
	store := newStore(t, load(t, l, opts))
	const n = 30
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range 8 {
		wg.Go(func() {
			var last uint64
			for {
				select {
				case <-stop:
					return
				default:
				}
				s := store.Current()
				if s.Version() < last {
					t.Error("reader observed version regression")
					return
				}
				last = s.Version()
				var c appConfig
				if err := s.Decode("app", &c); err != nil || c.Name != "defaults" {
					t.Error("reader observed partial snapshot")
					return
				}
			}
		})
	}
	for range n {
		next := load(t, l, opts)
		if err := store.Reload(context.Background(), next); err != nil {
			t.Error(err)
		}
	}
	close(stop)
	wg.Wait()
	if store.Current().Version() != n+1 {
		t.Fatal("lost a committed version")
	}
}
