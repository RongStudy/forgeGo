package redis

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCloseWaitsForPrewarmDial(t *testing.T) {
	for _, name := range []string{"explicit close", "startup cancellation"} {
		t.Run(name, func(t *testing.T) {
			startup := name == "startup cancellation"
			cfg := DefaultConfig()
			cfg.Enabled, cfg.PingOnStart = true, startup
			// Prewarming holds the only pool slot, so Ping waits for a connection.
			cfg.PoolSize, cfg.MinIdleConns, cfg.MaxRetries = 1, 1, 0
			cfg.DialTimeout, cfg.ConnectTimeout, cfg.PoolTimeout = "30s", "30s", "30s"
			deadline, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			ctx, cancel := context.WithCancel(deadline)
			defer cancel()
			started, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			markStarted := sync.OnceFunc(func() { close(started) })
			markCanceled := sync.OnceFunc(func() { close(canceled) })
			finishDial := sync.OnceFunc(func() { close(release) })
			defer finishDial()
			result := make(chan error, 1)
			go func() {
				client, err := open(ctx, cfg, func(dialCtx context.Context, _, _ string) (net.Conn, error) {
					markStarted()
					select {
					case <-dialCtx.Done():
						markCanceled()
						<-release
						return nil, dialCtx.Err()
					case <-deadline.Done():
						return nil, deadline.Err()
					}
				})
				if !startup && err == nil {
					<-started
					err = client.Close()
				}
				if startup && client != nil {
					err = errors.Join(err, client.Close(), errors.New("canceled startup returned a client"))
				}
				result <- err
			}()
			select {
			case <-started:
			case <-deadline.Done():
				t.Fatal("prewarm dial did not start")
			}
			var want error
			if startup {
				want = context.Canceled
				cancel()
			}
			select {
			case <-canceled:
			case <-deadline.Done():
				t.Fatal("cleanup did not cancel the prewarm dial")
			}
			select {
			case err := <-result:
				t.Fatalf("cleanup returned before the prewarm dial exited: %v", err)
			case <-time.After(20 * time.Millisecond):
			}
			finishDial()
			select {
			case err := <-result:
				if !errors.Is(err, want) {
					t.Fatalf("cleanup error = %v, want %v", err, want)
				}
			case <-deadline.Done():
				t.Fatal("cleanup did not finish after the dial exited")
			}
		})
	}
}

func TestStartupDialErrorUsesCommandRetryBudget(t *testing.T) {
	for _, retries := range []int{0, 2} {
		t.Run(fmt.Sprintf("max retries %d", retries), func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Enabled, cfg.MaxRetries = true, retries
			dialErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("test dial failed")}
			var calls atomic.Int32
			client, err := open(t.Context(), cfg, func(context.Context, string, string) (net.Conn, error) {
				calls.Add(1)
				return nil, dialErr
			})
			if client != nil || !errors.Is(err, dialErr) || int(calls.Load()) != 1+retries {
				t.Fatalf("client = %v, error = %v, dials = %d", client, err, calls.Load())
			}
		})
	}
}
