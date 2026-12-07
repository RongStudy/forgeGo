package redis

import (
	"context"
	"errors"
	"net"
	"sync"
	"syscall"
)

type dialFunc func(context.Context, string, string) (net.Conn, error)

type ownedDialer struct {
	life   context.Context
	cancel context.CancelFunc
	dial   dialFunc
	active sync.WaitGroup

	mu           sync.Mutex // serializes dial and connection registration with shutdown
	conns        map[*ownedConn]struct{}
	lateCloseErr error // read after active.Wait
}

func newOwnedDialer(life context.Context, cancel context.CancelFunc, dial dialFunc) *ownedDialer {
	return &ownedDialer{life: life, cancel: cancel, dial: dial, conns: make(map[*ownedConn]struct{})}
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
	if err != nil {
		return nil, err
	}

	d.mu.Lock()
	if d.life.Err() != nil {
		d.mu.Unlock()
		if err := conn.Close(); err != nil {
			d.mu.Lock()
			d.lateCloseErr = errors.Join(d.lateCloseErr, err)
			d.mu.Unlock()
		}
		return nil, ErrClosed
	}
	owned := &ownedConn{Conn: conn, owner: d}
	d.conns[owned] = struct{}{}
	d.mu.Unlock()
	if sysConn, ok := conn.(syscall.Conn); ok {
		return &ownedSyscallConn{owned, sysConn}, nil
	}
	return owned, nil
}

func (d *ownedDialer) closeConns() error {
	d.mu.Lock()
	d.cancel()
	conns := d.conns
	d.conns = nil
	d.mu.Unlock()

	var errs []error
	for conn := range conns {
		if err := conn.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

type ownedConn struct {
	net.Conn
	owner    *ownedDialer
	once     sync.Once
	closeErr error
}

func (c *ownedConn) Close() error {
	c.once.Do(func() {
		c.closeErr = c.Conn.Close()
		c.owner.mu.Lock()
		delete(c.owner.conns, c)
		c.owner.mu.Unlock()
	})
	return c.closeErr
}

// NetConn lets go-redis inspect transports that it would normally unwrap.
func (c *ownedConn) NetConn() net.Conn { return c.Conn }

// go-redis uses syscall.Conn directly for idle TCP connection health checks.
type ownedSyscallConn struct {
	*ownedConn
	syscall.Conn
}
