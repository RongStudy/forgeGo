package httpclient

import (
	"context"
	"slices"
	"sync"
)

// Registry owns a default client and an immutable mapping of named clients.
type Registry struct {
	clients map[string]*Client
	names   []string
	mu      sync.RWMutex
	closing bool
}

// NewRegistry takes ownership only on success. The map is copied.
func NewRegistry(defaultClient *Client, named map[string]*Client) (*Registry, error) {
	r := &Registry{clients: make(map[string]*Client, len(named)+1)}
	r.clients["default"] = defaultClient
	for name, client := range named {
		if !validClientName(name) || name == "default" {
			return nil, invalidConfig("registry name")
		}
		r.clients[name] = client
	}
	seen := make(map[*Client]bool, len(r.clients))
	for name, c := range r.clients {
		if c == nil || c.native == nil || seen[c] {
			return nil, invalidConfig("registry client")
		}
		seen[c] = true
		r.names = append(r.names, name)
	}
	slices.Sort(r.names)
	// Claim one client at a time and roll back on failure. No lock nesting
	// between clients: callers might attempt registries in different orders.
	for i, name := range r.names {
		c := r.clients[name]
		c.mu.Lock()
		if c.owner != nil || c.closing {
			c.mu.Unlock()
			for _, prior := range r.names[:i] {
				p := r.clients[prior]
				p.mu.Lock()
				p.owner = nil
				p.mu.Unlock()
			}
			return nil, invalidConfig("registry ownership")
		}
		c.owner = r
		c.mu.Unlock()
	}
	return r, nil
}

func validClientName(s string) bool {
	if len(s) == 0 || len(s) > 63 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for _, r := range s[1:] {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// Default returns the registry's default client.
func (r *Registry) Default() (*Client, error) { return r.Get("default") }

// Get looks up an exact name; an unknown name is not a fallback to default.
func (r *Registry) Get(name string) (*Client, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closing {
		return nil, ErrClientClosed
	}
	c, ok := r.clients[name]
	if !ok {
		return nil, ErrClientNotFound
	}
	return c, nil
}

// Names returns a sorted, independent copy, including "default".
func (r *Registry) Names() []string { return slices.Clone(r.names) }

// Shutdown stops admission for all clients before waiting on any one of them.
func (r *Registry) Shutdown(ctx context.Context) error {
	r.mu.Lock()
	r.closing = true
	for _, name := range r.names {
		r.clients[name].stopAdmission()
	}
	r.mu.Unlock()
	for _, name := range r.names {
		if err := r.clients[name].drain(ctx); err != nil {
			for _, rest := range r.names {
				r.clients[rest].terminate()
			}
			return err
		}
	}
	return nil
}

func (c *Client) admit() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		return false
	}
	c.active++
	return true
}

func (c *Client) release() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active--
	if c.closing && c.active == 0 {
		close(c.drained)
	}
}

func (c *Client) stopped() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closing
}

func (c *Client) stopAdmission() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		return
	}
	c.closing = true
	if c.active == 0 {
		close(c.drained)
	}
}

func (c *Client) terminate() {
	c.cancelLife()
	c.CloseIdleConnections()
}

func (c *Client) drain(ctx context.Context) error {
	select {
	case <-c.drained:
		c.terminate()
		return nil
	default:
	}
	select {
	case <-c.drained:
		c.terminate()
		return nil
	case <-ctx.Done():
		c.terminate()
		return ctx.Err()
	}
}

// Shutdown stops accepting requests, waits for managed bodies, and cancels
// unfinished work when ctx expires. Borrowed transports are never closed.
func (c *Client) Shutdown(ctx context.Context) error {
	c.stopAdmission()
	return c.drain(ctx)
}
