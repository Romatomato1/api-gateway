// Package balancer selects a backend for each incoming request from a
// route's backend pool, distributing load round-robin across whichever
// backends are currently marked healthy.
package balancer

import (
	"errors"
	"sync"
	"sync/atomic"
)

// ErrNoHealthyBackends is returned by Pool.Next when every backend in the
// pool is currently marked unhealthy.
var ErrNoHealthyBackends = errors.New("balancer: no healthy backends available")

// Backend is a single upstream target. Its health state is updated
// concurrently by the health checker while Next reads it on every request,
// so access to healthy is atomic rather than guarded by a mutex.
type Backend struct {
	Address string

	healthy atomic.Bool
}

// NewBackend creates a Backend that starts out healthy, since the health
// checker may not run its first probe for up to one interval.
func NewBackend(address string) *Backend {
	b := &Backend{Address: address}
	b.healthy.Store(true)
	return b
}

// Healthy reports whether the backend is currently eligible for traffic.
func (b *Backend) Healthy() bool {
	return b.healthy.Load()
}

// SetHealthy updates the backend's health state.
func (b *Backend) SetHealthy(healthy bool) {
	b.healthy.Store(healthy)
}

// Pool is a round-robin set of backends for a single route.
type Pool struct {
	mu       sync.RWMutex
	backends []*Backend
	next     uint64
}

// NewPool creates a Pool from a list of backend addresses, each starting
// out healthy.
func NewPool(addresses []string) *Pool {
	backends := make([]*Backend, len(addresses))
	for i, addr := range addresses {
		backends[i] = NewBackend(addr)
	}
	return &Pool{backends: backends}
}

// Backends returns the pool's backends in a fixed order, for use by the
// health checker.
func (p *Pool) Backends() []*Backend {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]*Backend, len(p.backends))
	copy(out, p.backends)
	return out
}

// Next returns the next healthy backend in round-robin order, skipping any
// backend currently marked unhealthy. It returns ErrNoHealthyBackends if
// none are healthy.
func (p *Pool) Next() (*Backend, error) {
	p.mu.RLock()
	backends := p.backends
	p.mu.RUnlock()

	n := len(backends)
	if n == 0 {
		return nil, ErrNoHealthyBackends
	}

	start := atomic.AddUint64(&p.next, 1)
	for i := 0; i < n; i++ {
		backend := backends[(int(start)+i)%n]
		if backend.Healthy() {
			return backend, nil
		}
	}
	return nil, ErrNoHealthyBackends
}
