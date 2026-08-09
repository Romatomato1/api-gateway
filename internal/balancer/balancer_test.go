package balancer

import "testing"

func TestPool_NextCyclesRoundRobin(t *testing.T) {
	pool := NewPool([]string{"a", "b", "c"})

	var got []string
	for i := 0; i < 6; i++ {
		backend, err := pool.Next()
		if err != nil {
			t.Fatalf("Next returned error: %v", err)
		}
		got = append(got, backend.Address)
	}

	want := []string{"b", "c", "a", "b", "c", "a"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("call %d = %q, want %q (full sequence: %v)", i, got[i], want[i], got)
		}
	}
}

func TestPool_NextSkipsUnhealthyBackends(t *testing.T) {
	pool := NewPool([]string{"a", "b", "c"})
	for _, backend := range pool.Backends() {
		if backend.Address == "b" {
			backend.SetHealthy(false)
		}
	}

	for i := 0; i < 6; i++ {
		backend, err := pool.Next()
		if err != nil {
			t.Fatalf("Next returned error: %v", err)
		}
		if backend.Address == "b" {
			t.Fatalf("Next returned unhealthy backend %q", backend.Address)
		}
	}
}

func TestPool_NextReturnsErrorWhenAllUnhealthy(t *testing.T) {
	pool := NewPool([]string{"a", "b"})
	for _, backend := range pool.Backends() {
		backend.SetHealthy(false)
	}

	if _, err := pool.Next(); err != ErrNoHealthyBackends {
		t.Fatalf("Next error = %v, want %v", err, ErrNoHealthyBackends)
	}
}

func TestPool_NextReturnsErrorForEmptyPool(t *testing.T) {
	pool := NewPool(nil)

	if _, err := pool.Next(); err != ErrNoHealthyBackends {
		t.Fatalf("Next error = %v, want %v", err, ErrNoHealthyBackends)
	}
}

func TestPool_BackendsReturnsSnapshotNotLiveSlice(t *testing.T) {
	pool := NewPool([]string{"a", "b"})
	snapshot := pool.Backends()
	snapshot[0] = NewBackend("mutated")

	original := pool.Backends()
	if original[0].Address != "a" {
		t.Fatalf("mutating the returned slice affected the pool: got %q, want %q", original[0].Address, "a")
	}
}

func TestBackend_NewBackendStartsHealthy(t *testing.T) {
	b := NewBackend("a")
	if !b.Healthy() {
		t.Fatal("NewBackend should start healthy")
	}
}

func TestBackend_SetHealthyUpdatesState(t *testing.T) {
	b := NewBackend("a")
	b.SetHealthy(false)
	if b.Healthy() {
		t.Fatal("SetHealthy(false) did not update state")
	}
	b.SetHealthy(true)
	if !b.Healthy() {
		t.Fatal("SetHealthy(true) did not update state")
	}
}
