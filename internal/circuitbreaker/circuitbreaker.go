// Package circuitbreaker implements a per-backend circuit breaker: after
// too many consecutive failures it stops sending requests to a backend for
// a cooldown period, then lets a limited number of trial requests through
// to decide whether the backend has recovered.
package circuitbreaker

import (
	"sync"
	"time"
)

// State is one of Closed, Open, or HalfOpen.
type State int

const (
	// Closed is the normal state: requests pass through and failures are
	// counted toward the failure threshold.
	Closed State = iota
	// Open rejects all requests until openDuration has elapsed.
	Open
	// HalfOpen allows a limited number of trial requests through to test
	// whether the backend has recovered.
	HalfOpen
)

func (s State) String() string {
	switch s {
	case Closed:
		return "closed"
	case Open:
		return "open"
	case HalfOpen:
		return "half-open"
	default:
		return "unknown"
	}
}

// Breaker is a circuit breaker for a single backend. It is safe for
// concurrent use.
type Breaker struct {
	failureThreshold    int
	openDuration        time.Duration
	halfOpenMaxRequests int

	mu                  sync.Mutex
	state               State
	consecutiveFailures int
	openedAt            time.Time
	halfOpenInFlight    int
}

// New creates a Breaker starting in the Closed state. It opens after
// failureThreshold consecutive failures, stays open for openDuration, then
// allows up to halfOpenMaxRequests concurrent trial requests through while
// half-open.
func New(failureThreshold int, openDuration time.Duration, halfOpenMaxRequests int) *Breaker {
	return &Breaker{
		failureThreshold:    failureThreshold,
		openDuration:        openDuration,
		halfOpenMaxRequests: halfOpenMaxRequests,
	}
}

// Allow reports whether a request should be sent to the backend right now.
// Callers that get true back must report the outcome via RecordResult.
func (b *Breaker) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.state == Open && time.Since(b.openedAt) >= b.openDuration {
		b.state = HalfOpen
		b.halfOpenInFlight = 0
	}

	switch b.state {
	case Closed:
		return true
	case HalfOpen:
		if b.halfOpenInFlight >= b.halfOpenMaxRequests {
			return false
		}
		b.halfOpenInFlight++
		return true
	default: // Open
		return false
	}
}

// RecordResult reports the outcome of a request that a prior call to Allow
// permitted. In Closed, consecutive failures accumulate toward
// failureThreshold before tripping to Open. In HalfOpen, a single success
// closes the breaker and a single failure reopens it.
func (b *Breaker) RecordResult(success bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case Closed:
		if success {
			b.consecutiveFailures = 0
			return
		}
		b.consecutiveFailures++
		if b.consecutiveFailures >= b.failureThreshold {
			b.state = Open
			b.openedAt = time.Now()
			b.consecutiveFailures = 0
		}
	case HalfOpen:
		b.halfOpenInFlight--
		if success {
			b.state = Closed
			b.consecutiveFailures = 0
		} else {
			b.state = Open
			b.openedAt = time.Now()
		}
	case Open:
		// A result arriving while Open means Allow already moved on; ignore it.
	}
}

// State returns the breaker's current state.
func (b *Breaker) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}
