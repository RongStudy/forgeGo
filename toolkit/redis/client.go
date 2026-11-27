package redis

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/internal/safeerr"
	native "github.com/redis/go-redis/v9"
)

var (
	// ErrDisabled indicates that no client was constructed.
	ErrDisabled = errors.New("redis is disabled")
	// ErrClosed indicates that the client is no longer owned by the application.
	ErrClosed = errors.New("redis is closed")
)

// Client owns one native single-node client and its connection pool.
type Client struct {
	raw      *native.Client
	timeout  time.Duration
	closed   atomic.Bool
	once     sync.Once
	closeErr error
	dial     *ownedDialer
}

// Open creates no client for disabled configuration and closes a newly created
// client on startup Ping failure. It never starts business workers.
func Open(ctx context.Context, c Config) (*Client, error) {
	return open(ctx, c, nil)
}

type dialFunc func(context.Context, string, string) (net.Conn, error)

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
	opts := &native.Options{Addr: c.Addr, Username: c.Username, Password: c.Password, DB: c.DB, PoolSize: c.PoolSize, MinIdleConns: c.MinIdleConns, DialTimeout: dur(c.DialTimeout), ReadTimeout: dur(c.ReadTimeout), WriteTimeout: dur(c.WriteTimeout), PoolTimeout: dur(c.PoolTimeout), MaxRetries: retries, ContextTimeoutEnabled: true}
	if dial == nil {
		dial = native.NewDialer(opts)
	}
	// The pool may dial without a request context for idle connections or
	// recovery. Those dials still belong to this client, not its Open caller.
	life, cancel := context.WithCancel(context.Background())
	owned := &ownedDialer{life: life, cancel: cancel, dial: dial}
	opts.Dialer = owned.connect
	client := &Client{raw: native.NewClient(opts), timeout: dur(c.ConnectTimeout), dial: owned}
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

// Close cancels and waits for owned network dials and closes the native pool once.
func (c *Client) Close() error {
	c.once.Do(func() {
		c.closed.Store(true)
		c.dial.mu.Lock()
		c.dial.cancel()
		c.dial.mu.Unlock()
		c.closeErr = safeerr.Wrap("close Redis", c.raw.Close())
		c.dial.active.Wait()
	})
	return c.closeErr
}

type ownedDialer struct {
	life   context.Context
	cancel context.CancelFunc
	dial   dialFunc
	mu     sync.Mutex // serializes dial registration with cancellation
	active sync.WaitGroup
}

func (d *ownedDialer) connect(ctx context.Context, network, address string) (net.Conn, error) {
	d.mu.Lock()
	if d.life.Err() != nil {
		d.mu.Unlock()
		return nil, ErrClosed
	}
	d.active.Add(1)
	d.mu.Unlock()
	defer d.active.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(d.life, cancel)
	defer stop()
	conn, err := d.dial(ctx, network, address)
	if d.life.Err() != nil && err == nil {
		_ = conn.Close()
		return nil, ErrClosed
	}
	return conn, err
}
