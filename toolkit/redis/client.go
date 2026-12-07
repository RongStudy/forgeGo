package redis

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/RongStudy/forgeGo/internal/safeerr"
	native "github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"
)

var (
	// ErrDisabled indicates that no client was constructed.
	ErrDisabled = errors.New("redis is disabled")
	// ErrClosed indicates that the client is no longer owned by the application.
	ErrClosed = errors.New("redis is closed")
)

// Client owns one native single-node client and its connection pool.
type Client struct {
	raw       *native.Client
	timeout   time.Duration
	closed    atomic.Bool
	closeDone chan struct{}
	closeErr  error
	dial      *ownedDialer
}

// Open creates no client for disabled configuration and closes a newly created
// client on startup Ping failure. It never starts business workers.
func Open(ctx context.Context, c Config) (*Client, error) {
	return open(ctx, c, nil)
}

func open(ctx context.Context, c Config, dial dialFunc) (*Client, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if !c.Enabled {
		return nil, ErrDisabled
	}
	if e := c.Validate(); e != nil {
		return nil, e
	}
	dur := func(v string) time.Duration { d, _ := time.ParseDuration(v); return d }
	retries := c.MaxRetries
	if retries == 0 {
		retries = -1
	}
	opts := &native.Options{
		Addr: c.Addr, Username: c.Username, Password: c.Password, DB: c.DB,
		PoolSize: c.PoolSize, MinIdleConns: c.MinIdleConns,
		DialTimeout: dur(c.DialTimeout), ReadTimeout: dur(c.ReadTimeout),
		WriteTimeout: dur(c.WriteTimeout), PoolTimeout: dur(c.PoolTimeout),
		MaxRetries: retries, ContextTimeoutEnabled: true,
		// Keep pipeline traffic on the configured pool and use one dial attempt
		// per acquisition. The configured retry budget still applies to commands.
		PipelinePoolSize: -1,
		DialerRetries:    1,
		// Maintenance notifications can move connections to another endpoint.
		MaintNotificationsConfig: &maintnotifications.Config{Mode: maintnotifications.ModeDisabled},
	}
	if dial == nil {
		dial = native.NewDialer(opts)
	}
	// The pool can dial independently of a command for queued requests, idle
	// prewarming and recovery. Each network dial shares the client's lifetime.
	life, cancel := context.WithCancel(context.Background())
	owned := newOwnedDialer(life, cancel, dial)
	opts.Dialer = owned.connect
	client := &Client{
		raw: native.NewClient(opts), timeout: dur(c.ConnectTimeout),
		closeDone: make(chan struct{}), dial: owned,
	}
	if c.PingOnStart {
		if e := client.Ping(ctx); e != nil {
			return nil, errors.Join(e, client.Close())
		}
	}
	return client, nil
}

// Raw exposes the native command API. Its lifetime belongs to Client/the App.
func (c *Client) Raw() native.UniversalClient { return c.raw }

// Ping performs a bounded readiness check using the caller's context.
func (c *Client) Ping(ctx context.Context) error {
	if c.closed.Load() {
		return ErrClosed
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	return safeerr.Wrap("ping Redis", c.raw.Ping(ctx).Err())
}

// Close closes the owned connections and native client and waits for cleanup.
func (c *Client) Close() error {
	return c.CloseContext(context.Background())
}

// CloseContext starts closing the client and waits for cleanup or ctx cancellation.
// The context bounds only the caller's wait. Concurrent callers share the same
// cleanup operation, and Close can retrieve its final result.
func (c *Client) CloseContext(ctx context.Context) error {
	if c.closed.CompareAndSwap(false, true) {
		if ctx.Done() == nil {
			c.finishClose()
		} else {
			go c.finishClose()
		}
	}
	select {
	case <-c.closeDone:
		return c.closeErr
	default:
	}
	select {
	case <-c.closeDone:
		return c.closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) finishClose() {
	// Some native operations drain before closing their transports. Close the
	// sockets first to interrupt any I/O, including untracked Pub/Sub handshakes.
	connErr := c.dial.closeConns()
	nativeErr := c.raw.Close()
	c.dial.active.Wait()
	c.closeErr = safeerr.Wrap("close Redis", errors.Join(connErr, nativeErr, c.dial.lateCloseErr))
	close(c.closeDone)
}
