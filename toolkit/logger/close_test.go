package logger

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type stuckFile struct {
	entered, release chan struct{}
	closed           int
	writeBlocked     bool
	closeErr         error
}

func (f *stuckFile) Write(p []byte) (int, error) {
	if f.writeBlocked {
		close(f.entered)
		<-f.release
	}
	return len(p), nil
}

func (f *stuckFile) Sync() error { return nil }
func (f *stuckFile) Close() error {
	f.closed++
	if !f.writeBlocked {
		close(f.entered)
		<-f.release
	}
	return f.closeErr
}

func TestCloseContextBoundsOwnedCleanupAndFinishesOnce(t *testing.T) {
	for _, blocked := range []string{"write", "close"} {
		t.Run(blocked, func(t *testing.T) {
			failure := errors.New("file finalization error")
			f := &stuckFile{entered: make(chan struct{}), release: make(chan struct{}), writeBlocked: blocked == "write", closeErr: failure}
			unblock := sync.OnceFunc(func() { close(f.release) })
			defer unblock()
			state := &state{writer: f, done: make(chan struct{})}
			l := &Logger{state: state}
			sink := ownedSink{state}
			if f.writeBlocked {
				go func() { _, _ = sink.Write(nil) }()
				select {
				case <-f.entered:
				case <-time.After(time.Second):
					t.Fatal("write did not start")
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- l.CloseContext(ctx) }()
			if !f.writeBlocked {
				select {
				case <-f.entered:
				case <-time.After(time.Second):
					t.Fatal("file cleanup did not start")
				}
			}
			cancel()
			select {
			case err := <-result:
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("close did not respect cancelling context")
			}
			if n, err := sink.Write([]byte("late")); n != 4 || err != nil || !state.closed.Load() {
				t.Fatal("closed output did not reject new writes", n, err)
			}
			unblock()
			wait, stop := context.WithTimeout(t.Context(), time.Second)
			defer stop()
			if err := l.CloseContext(wait); !errors.Is(err, failure) {
				t.Fatal(err)
			}
			if err := l.Close(); !errors.Is(err, failure) || f.closed != 1 {
				t.Fatal("file was not closed exactly once", err, f.closed)
			}
		})
	}
}
