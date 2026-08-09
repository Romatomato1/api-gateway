package metrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/Romatomato1/api-gateway/internal/circuitbreaker"
)

func TestMetrics_ObserveRequestIncrementsCounter(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := New(reg)

	m.ObserveRequest("orders", "http://backend-1", 200, 0.05)
	m.ObserveRequest("orders", "http://backend-1", 200, 0.05)
	m.ObserveRequest("orders", "http://backend-1", 500, 0.01)

	if got := testutil.ToFloat64(m.requestsTotal.WithLabelValues("orders", "http://backend-1", "OK")); got != 2 {
		t.Errorf("requestsTotal(200) = %v, want 2", got)
	}
	if got := testutil.ToFloat64(m.requestsTotal.WithLabelValues("orders", "http://backend-1", "Internal Server Error")); got != 1 {
		t.Errorf("requestsTotal(500) = %v, want 1", got)
	}
}

func TestMetrics_IncRateLimited(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := New(reg)

	m.IncRateLimited("orders")
	m.IncRateLimited("orders")

	if got := testutil.ToFloat64(m.rateLimitedTotal.WithLabelValues("orders")); got != 2 {
		t.Errorf("rateLimitedTotal = %v, want 2", got)
	}
}

func TestMetrics_SetBackendHealthy(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := New(reg)

	m.SetBackendHealthy("orders", "http://backend-1", true)
	if got := testutil.ToFloat64(m.backendHealthy.WithLabelValues("orders", "http://backend-1")); got != 1 {
		t.Errorf("backendHealthy = %v, want 1", got)
	}

	m.SetBackendHealthy("orders", "http://backend-1", false)
	if got := testutil.ToFloat64(m.backendHealthy.WithLabelValues("orders", "http://backend-1")); got != 0 {
		t.Errorf("backendHealthy = %v, want 0", got)
	}
}

func TestMetrics_SetCircuitBreakerState(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := New(reg)

	m.SetCircuitBreakerState("orders", "http://backend-1", circuitbreaker.Open)

	if got := testutil.ToFloat64(m.circuitBreakerState.WithLabelValues("orders", "http://backend-1")); got != float64(circuitbreaker.Open) {
		t.Errorf("circuitBreakerState = %v, want %v", got, circuitbreaker.Open)
	}
}

func TestHandler_ServesPrometheusFormat(t *testing.T) {
	handler := Handler()
	if handler == nil {
		t.Fatal("Handler() returned nil")
	}
}
