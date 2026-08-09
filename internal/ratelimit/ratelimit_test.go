package ratelimit

import (
	"context"
	"testing"
	"time"
)

func TestLimiter_AllowsUpToBurstThenBlocks(t *testing.T) {
	limiter := New(1, 3)

	for i := 0; i < 3; i++ {
		if !limiter.Allow("client-a") {
			t.Fatalf("request %d within burst should be allowed", i)
		}
	}
	if limiter.Allow("client-a") {
		t.Fatal("request beyond burst should be denied")
	}
}

func TestLimiter_RefillsOverTime(t *testing.T) {
	limiter := New(100, 1)

	if !limiter.Allow("client-a") {
		t.Fatal("first request should be allowed")
	}
	if limiter.Allow("client-a") {
		t.Fatal("second immediate request should be denied (burst of 1)")
	}

	time.Sleep(20 * time.Millisecond)

	if !limiter.Allow("client-a") {
		t.Fatal("request after refill window should be allowed")
	}
}

func TestLimiter_TracksClientsIndependently(t *testing.T) {
	limiter := New(1, 1)

	if !limiter.Allow("client-a") {
		t.Fatal("client-a first request should be allowed")
	}
	if !limiter.Allow("client-b") {
		t.Fatal("client-b should have its own independent bucket")
	}
	if limiter.Allow("client-a") {
		t.Fatal("client-a second immediate request should be denied")
	}
}

func TestLimiter_CleanupRemovesStaleClients(t *testing.T) {
	limiter := New(1, 1)
	limiter.Allow("client-a")

	if got := limiter.ClientCount(); got != 1 {
		t.Fatalf("ClientCount = %d, want 1", got)
	}

	time.Sleep(10 * time.Millisecond)
	limiter.Cleanup(5 * time.Millisecond)

	if got := limiter.ClientCount(); got != 0 {
		t.Fatalf("ClientCount after cleanup = %d, want 0", got)
	}
}

func TestLimiter_CleanupKeepsRecentClients(t *testing.T) {
	limiter := New(1, 1)
	limiter.Allow("client-a")

	limiter.Cleanup(time.Hour)

	if got := limiter.ClientCount(); got != 1 {
		t.Fatalf("ClientCount after cleanup = %d, want 1 (client seen recently should survive)", got)
	}
}

func TestLimiter_RunCleanupStopsOnContextCancel(t *testing.T) {
	limiter := New(1, 1)
	limiter.Allow("client-a")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	done := make(chan struct{})
	go func() {
		limiter.RunCleanup(ctx, 5*time.Millisecond, 10*time.Millisecond)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("RunCleanup did not return after context cancellation")
	}

	if got := limiter.ClientCount(); got != 0 {
		t.Fatalf("ClientCount after RunCleanup = %d, want 0", got)
	}
}
