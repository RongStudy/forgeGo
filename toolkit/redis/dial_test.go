package redis

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestCloseWaitsForPrewarmDial(t *testing.T) {
	type startupPing struct{}
	for _, ping := range []bool{false, true} {
		name := "close"
		if ping {
			name = "startup failure"
		}
		t.Run(name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Enabled, cfg.PingOnStart, cfg.MinIdleConns, cfg.MaxRetries = true, ping, 1, 0
			started, finished := make(chan struct{}), make(chan struct{})
			sentinel := errors.New("startup ping failed")
			ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), startupPing{}, true), 2*time.Second)
			defer cancel()
			client, err := open(ctx, cfg, func(dialCtx context.Context, _, _ string) (net.Conn, error) {
				if dialCtx.Value(startupPing{}) != nil {
					select {
					case <-started:
						return nil, sentinel
					case <-dialCtx.Done():
						return nil, dialCtx.Err()
					}
				}
				close(started)
				defer close(finished)
				<-dialCtx.Done()
				return nil, dialCtx.Err()
			})
			if ping {
				if client != nil || !errors.Is(err, sentinel) {
					t.Fatal(client, err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				select {
				case <-started:
				case <-ctx.Done():
					_ = client.Close()
					t.Fatal("prewarm did not start")
				}
				if err := client.Close(); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-finished:
			default:
				t.Fatal("cleanup returned before the in-flight prewarm dial finished")
			}
		})
	}
}
