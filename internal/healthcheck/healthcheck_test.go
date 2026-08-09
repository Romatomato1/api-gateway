package healthcheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Romatomato1/api-gateway/internal/balancer"
)

func TestThresholdTracker_FlipsUnhealthyAfterConsecutiveFailures(t *testing.T) {
	tracker := &thresholdTracker{healthy: true}

	if flipped, healthy := tracker.record(false, 3, 2); flipped || !healthy {
		t.Fatalf("failure 1: flipped=%v healthy=%v, want flipped=false healthy=true", flipped, healthy)
	}
	if flipped, healthy := tracker.record(false, 3, 2); flipped || !healthy {
		t.Fatalf("failure 2: flipped=%v healthy=%v, want flipped=false healthy=true", flipped, healthy)
	}
	flipped, healthy := tracker.record(false, 3, 2)
	if !flipped || healthy {
		t.Fatalf("failure 3: flipped=%v healthy=%v, want flipped=true healthy=false", flipped, healthy)
	}
}

func TestThresholdTracker_SuccessResetsFailureRun(t *testing.T) {
	tracker := &thresholdTracker{healthy: true}

	tracker.record(false, 2, 2)
	tracker.record(true, 2, 2)
	flipped, healthy := tracker.record(false, 2, 2)
	if flipped || !healthy {
		t.Fatalf("after a success reset the run, one more failure should not flip: flipped=%v healthy=%v", flipped, healthy)
	}
}

func TestThresholdTracker_FlipsHealthyAfterConsecutiveSuccesses(t *testing.T) {
	tracker := &thresholdTracker{healthy: false}

	if flipped, healthy := tracker.record(true, 2, 2); flipped || healthy {
		t.Fatalf("success 1: flipped=%v healthy=%v, want flipped=false healthy=false", flipped, healthy)
	}
	flipped, healthy := tracker.record(true, 2, 2)
	if !flipped || !healthy {
		t.Fatalf("success 2: flipped=%v healthy=%v, want flipped=true healthy=true", flipped, healthy)
	}
}

func TestThresholdTracker_FailureResetsSuccessRun(t *testing.T) {
	tracker := &thresholdTracker{healthy: false}

	tracker.record(true, 2, 2)
	tracker.record(false, 2, 2)
	flipped, healthy := tracker.record(true, 2, 2)
	if flipped || healthy {
		t.Fatalf("after a failure reset the run, one more success should not flip: flipped=%v healthy=%v", flipped, healthy)
	}
}

func TestChecker_ProbeSucceedsOn2xx(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	checker := New(nil)
	if !checker.probe(context.Background(), server.URL, time.Second) {
		t.Fatal("probe should succeed for a 200 response")
	}
}

func TestChecker_ProbeFailsOn5xx(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	checker := New(nil)
	if checker.probe(context.Background(), server.URL, time.Second) {
		t.Fatal("probe should fail for a 503 response")
	}
}

func TestChecker_ProbeFailsOnTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	checker := New(nil)
	if checker.probe(context.Background(), server.URL, time.Millisecond) {
		t.Fatal("probe should fail when the request exceeds its timeout")
	}
}

func TestChecker_RunMarksBackendUnhealthyAfterFailures(t *testing.T) {
	var healthy atomic.Bool
	healthy.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if healthy.Load() {
			w.WriteHeader(http.StatusOK)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	healthy.Store(false)

	backend := balancer.NewBackend(server.URL)
	checker := New(nil)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	done := make(chan struct{})
	go func() {
		checker.Run(ctx, backend, "/", 5*time.Millisecond, 20*time.Millisecond, 2, 2)
		close(done)
	}()

	deadline := time.After(500 * time.Millisecond)
	for backend.Healthy() {
		select {
		case <-deadline:
			t.Fatal("backend was never marked unhealthy")
		case <-time.After(5 * time.Millisecond):
		}
	}

	cancel()
	<-done
}
