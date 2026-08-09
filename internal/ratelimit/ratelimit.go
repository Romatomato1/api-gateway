// Package ratelimit enforces a per-client token-bucket rate limit. Each
// distinct client key (typically a remote IP or API key) gets its own
// independent bucket, so one noisy client can't exhaust another's quota.
package ratelimit

import (
	"context"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limiter tracks one token bucket per client key.
type Limiter struct {
	requestsPerSecond float64
	burst             int

	mu      sync.Mutex
	clients map[string]*clientBucket
}

type clientBucket struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// New creates a Limiter where each client is allowed requestsPerSecond
// requests per second on average, with bursts up to burst requests.
func New(requestsPerSecond float64, burst int) *Limiter {
	return &Limiter{
		requestsPerSecond: requestsPerSecond,
		burst:             burst,
		clients:           make(map[string]*clientBucket),
	}
}

// Allow reports whether a request from the given client key should be
// permitted right now, consuming a token from that client's bucket if so.
// A client key is seen for the first time gets a fresh, full bucket.
func (l *Limiter) Allow(clientKey string) bool {
	l.mu.Lock()
	bucket, ok := l.clients[clientKey]
	if !ok {
		bucket = &clientBucket{
			limiter: rate.NewLimiter(rate.Limit(l.requestsPerSecond), l.burst),
		}
		l.clients[clientKey] = bucket
	}
	bucket.lastSeen = time.Now()
	l.mu.Unlock()

	return bucket.limiter.Allow()
}

// Cleanup removes buckets for clients not seen since staleAfter ago,
// preventing unbounded growth of the client map as new IPs/keys churn
// through over time.
func (l *Limiter) Cleanup(staleAfter time.Duration) {
	cutoff := time.Now().Add(-staleAfter)

	l.mu.Lock()
	defer l.mu.Unlock()
	for key, bucket := range l.clients {
		if bucket.lastSeen.Before(cutoff) {
			delete(l.clients, key)
		}
	}
}

// RunCleanup periodically calls Cleanup until ctx is canceled. It blocks,
// so callers should run it in its own goroutine.
func (l *Limiter) RunCleanup(ctx context.Context, interval, staleAfter time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			l.Cleanup(staleAfter)
		}
	}
}

// ClientCount returns the number of distinct client keys currently
// tracked. Intended for tests and metrics.
func (l *Limiter) ClientCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.clients)
}
