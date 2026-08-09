// Package metrics defines the gateway's Prometheus instrumentation:
// request counts and latency, rate-limit rejections, backend health, and
// circuit breaker state, each broken down by route and backend.
package metrics

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/Romatomato1/api-gateway/internal/circuitbreaker"
)

// Metrics holds the gateway's Prometheus collectors.
type Metrics struct {
	requestsTotal       *prometheus.CounterVec
	requestDuration     *prometheus.HistogramVec
	rateLimitedTotal    *prometheus.CounterVec
	backendHealthy      *prometheus.GaugeVec
	circuitBreakerState *prometheus.GaugeVec
}

// New creates and registers the gateway's collectors against reg.
func New(reg prometheus.Registerer) *Metrics {
	factory := promauto.With(reg)

	return &Metrics{
		requestsTotal: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_requests_total",
			Help: "Total requests proxied, by route, backend, and response status code.",
		}, []string{"route", "backend", "status_code"}),

		requestDuration: factory.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "gateway_request_duration_seconds",
			Help:    "Latency of proxied requests, by route and backend.",
			Buckets: prometheus.DefBuckets,
		}, []string{"route", "backend"}),

		rateLimitedTotal: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_rate_limited_total",
			Help: "Total requests rejected by the rate limiter, by route.",
		}, []string{"route"}),

		backendHealthy: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gateway_backend_healthy",
			Help: "Whether a backend is currently considered healthy (1) or not (0).",
		}, []string{"route", "backend"}),

		circuitBreakerState: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gateway_circuit_breaker_state",
			Help: "Circuit breaker state per backend: 0=closed, 1=open, 2=half-open.",
		}, []string{"route", "backend"}),
	}
}

// ObserveRequest records the outcome of a proxied request.
func (m *Metrics) ObserveRequest(route, backend string, statusCode int, durationSeconds float64) {
	status := http.StatusText(statusCode)
	if status == "" {
		status = "unknown"
	}
	m.requestsTotal.WithLabelValues(route, backend, status).Inc()
	m.requestDuration.WithLabelValues(route, backend).Observe(durationSeconds)
}

// IncRateLimited records a request rejected by the rate limiter.
func (m *Metrics) IncRateLimited(route string) {
	m.rateLimitedTotal.WithLabelValues(route).Inc()
}

// SetBackendHealthy records a backend's current health state.
func (m *Metrics) SetBackendHealthy(route, backend string, healthy bool) {
	value := 0.0
	if healthy {
		value = 1.0
	}
	m.backendHealthy.WithLabelValues(route, backend).Set(value)
}

// SetCircuitBreakerState records a backend's current circuit breaker state.
func (m *Metrics) SetCircuitBreakerState(route, backend string, state circuitbreaker.State) {
	m.circuitBreakerState.WithLabelValues(route, backend).Set(float64(state))
}

// Handler returns the HTTP handler that serves metrics in the Prometheus
// exposition format.
func Handler() http.Handler {
	return promhttp.Handler()
}
