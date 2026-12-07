package redis

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	mini "github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	native "github.com/redis/go-redis/v9"
)

func TestCloseInterruptsNativeRedisIO(t *testing.T) {
	for _, command := range []string{"HELLO", "BLPOP"} {
		t.Run(command, func(t *testing.T) {
			redis := mini.RunT(t)
			cfg := DefaultConfig()
			cfg.Enabled, cfg.Addr, cfg.MaxRetries = true, redis.Addr(), 0
			cfg.PingOnStart = command == "BLPOP"
			cfg.ReadTimeout = "30s"
			client, err := Open(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = client.Close() })

			started, release := make(chan struct{}), make(chan struct{})
			markStarted := sync.OnceFunc(func() { close(started) })
			defer close(release)
			redis.Server().SetPreHook(func(peer *server.Peer, name string, _ ...string) bool {
				if name != command {
					return false
				}
				markStarted()
				<-release
				peer.WriteError("ERR test released stalled reply")
				return true
			})

			ioResult := make(chan error, 1)
			if command == "HELLO" {
				// Upstream tracks Pub/Sub sockets only after the handshake.
				sub := client.Raw().Subscribe(t.Context())
				go func() {
					err := sub.Subscribe(t.Context(), "test")
					_ = sub.Close()
					ioResult <- err
				}()
			} else {
				ap, err := client.Raw().AutoPipeline()
				if err != nil {
					t.Fatal(err)
				}
				// BLPOP with zero timeout waits without a socket read deadline.
				go func() { ioResult <- ap.BLPop(t.Context(), 0, "test").Err() }()
			}

			deadline, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			select {
			case <-started:
			case <-deadline.Done():
				t.Fatalf("server did not receive %s", command)
			}
			closeResult := make(chan error, 1)
			go func() { closeResult <- client.Close() }()
			select {
			case err := <-closeResult:
				if err != nil {
					t.Fatal(err)
				}
			case <-deadline.Done():
				t.Fatalf("Close did not finish while %s was stalled", command)
			}
			select {
			case err := <-ioResult:
				if !errors.Is(err, net.ErrClosed) {
					t.Fatalf("%s error = %v, want closed socket", command, err)
				}
			case <-deadline.Done():
				t.Fatalf("Close left %s waiting on its socket", command)
			}
		})
	}
}

func TestStartupRollbackPreservesSocketCloseError(t *testing.T) {
	redis := mini.RunT(t)
	redis.Server().SetPreHook(func(peer *server.Peer, command string, _ ...string) bool {
		if command != "PING" {
			return false
		}
		peer.WriteError("ERR startup rejected")
		return true
	})
	cfg := DefaultConfig()
	cfg.Enabled, cfg.Addr = true, redis.Addr()
	closeErr := errors.New("private transport failure")
	dialer := &net.Dialer{}
	client, err := open(t.Context(), cfg, func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return closeErrorConn{conn, closeErr}, nil
	})
	if client != nil {
		_ = client.Close()
		t.Fatal("failed startup returned a client")
	}
	if !native.HasErrorPrefix(err, "startup rejected") || !errors.Is(err, closeErr) || strings.Contains(err.Error(), closeErr.Error()) {
		t.Fatalf("Open error = %v, want Redis startup error and sanitized socket close error", err)
	}
}

func TestCloseContextKeepsLateDialCleanupResult(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled, cfg.PingOnStart, cfg.MinIdleConns = true, false, 1
	started, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	finishDial := sync.OnceFunc(func() { close(release) })
	defer finishDial()
	conn, peer := net.Pipe()
	t.Cleanup(func() { _ = conn.Close(); _ = peer.Close() })
	closeErr := errors.New("private transport failure")
	client, err := open(t.Context(), cfg, func(ctx context.Context, _, _ string) (net.Conn, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		<-release
		return closeErrorConn{conn, closeErr}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	deadline, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	select {
	case <-started:
	case <-deadline.Done():
		t.Fatal("idle dial did not start")
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Now())
	defer cancel()
	if err := client.CloseContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CloseContext error = %v, want deadline exceeded", err)
	}
	select {
	case <-canceled:
	case <-deadline.Done():
		t.Fatal("expired waiter did not start cleanup")
	}
	if err := client.Ping(t.Context()); !errors.Is(err, ErrClosed) {
		t.Fatalf("Ping error = %v, want ErrClosed", err)
	}

	finishDial()
	err = client.CloseContext(deadline)
	if !errors.Is(err, closeErr) || strings.Contains(err.Error(), closeErr.Error()) {
		t.Fatalf("final close error = %v, want sanitized socket close error", err)
	}
	if err := client.Close(); !errors.Is(err, closeErr) {
		t.Fatalf("repeated Close error = %v, want original cause", err)
	}
}

type closeErrorConn struct {
	net.Conn
	err error
}

func (c closeErrorConn) Close() error { return errors.Join(c.Conn.Close(), c.err) }
