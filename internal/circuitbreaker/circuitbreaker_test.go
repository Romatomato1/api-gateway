package circuitbreaker

import (
	"testing"
	"time"
)

func TestBreaker_StartsClosedAndAllows(t *testing.T) {
	b := New(3, time.Second, 1)
	if b.State() != Closed {
		t.Fatalf("State = %v, want Closed", b.State())
	}
	if !b.Allow() {
		t.Fatal("Allow should return true when closed")
	}
}

func TestBreaker_OpensAfterConsecutiveFailures(t *testing.T) {
	b := New(3, time.Second, 1)

	b.Allow()
	b.RecordResult(false)
	b.Allow()
	b.RecordResult(false)
	if b.State() != Closed {
		t.Fatalf("State after 2 failures = %v, want Closed", b.State())
	}

	b.Allow()
	b.RecordResult(false)
	if b.State() != Open {
		t.Fatalf("State after 3 failures = %v, want Open", b.State())
	}
}

func TestBreaker_SuccessResetsFailureCount(t *testing.T) {
	b := New(2, time.Second, 1)

	b.Allow()
	b.RecordResult(false)
	b.Allow()
	b.RecordResult(true)
	b.Allow()
	b.RecordResult(false)

	if b.State() != Closed {
		t.Fatalf("State = %v, want Closed (success should have reset the failure run)", b.State())
	}
}

func TestBreaker_DeniesRequestsWhileOpen(t *testing.T) {
	b := New(1, time.Hour, 1)

	b.Allow()
	b.RecordResult(false)
	if b.State() != Open {
		t.Fatalf("State = %v, want Open", b.State())
	}

	if b.Allow() {
		t.Fatal("Allow should return false while open and cooldown has not elapsed")
	}
}

func TestBreaker_TransitionsToHalfOpenAfterCooldown(t *testing.T) {
	b := New(1, 10*time.Millisecond, 1)

	b.Allow()
	b.RecordResult(false)
	if b.State() != Open {
		t.Fatalf("State = %v, want Open", b.State())
	}

	time.Sleep(20 * time.Millisecond)

	if !b.Allow() {
		t.Fatal("Allow should return true once cooldown has elapsed, admitting a trial request")
	}
	if b.State() != HalfOpen {
		t.Fatalf("State = %v, want HalfOpen", b.State())
	}
}

func TestBreaker_HalfOpenSuccessCloses(t *testing.T) {
	b := New(1, 10*time.Millisecond, 1)
	b.Allow()
	b.RecordResult(false)
	time.Sleep(20 * time.Millisecond)

	if !b.Allow() {
		t.Fatal("trial request should be allowed")
	}
	b.RecordResult(true)

	if b.State() != Closed {
		t.Fatalf("State after successful trial = %v, want Closed", b.State())
	}
}

func TestBreaker_HalfOpenFailureReopens(t *testing.T) {
	b := New(1, 10*time.Millisecond, 1)
	b.Allow()
	b.RecordResult(false)
	time.Sleep(20 * time.Millisecond)

	if !b.Allow() {
		t.Fatal("trial request should be allowed")
	}
	b.RecordResult(false)

	if b.State() != Open {
		t.Fatalf("State after failed trial = %v, want Open", b.State())
	}
	if b.Allow() {
		t.Fatal("Allow should return false immediately after reopening")
	}
}

func TestBreaker_HalfOpenLimitsConcurrentTrialRequests(t *testing.T) {
	b := New(1, 10*time.Millisecond, 2)
	b.Allow()
	b.RecordResult(false)
	time.Sleep(20 * time.Millisecond)

	allowed := 0
	for i := 0; i < 5; i++ {
		if b.Allow() {
			allowed++
		}
	}

	if allowed != 2 {
		t.Fatalf("allowed = %d, want 2 (halfOpenMaxRequests)", allowed)
	}
}

func TestState_String(t *testing.T) {
	cases := map[State]string{
		Closed:    "closed",
		Open:      "open",
		HalfOpen:  "half-open",
		State(99): "unknown",
	}
	for state, want := range cases {
		if got := state.String(); got != want {
			t.Errorf("State(%d).String() = %q, want %q", state, got, want)
		}
	}
}
