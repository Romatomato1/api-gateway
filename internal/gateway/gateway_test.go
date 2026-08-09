package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/Romatomato1/api-gateway/internal/config"
	"github.com/Romatomato1/api-gateway/internal/metrics"
)

func newTestMetrics() *metrics.Metrics {
	return metrics.New(prometheus.NewRegistry())
}

func backendServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestGateway_RoutesToMatchingPrefix(t *testing.T) {
	orders := backendServer(t, "orders-backend")
	users := backendServer(t, "users-backend")

	cfg := &config.Config{Routes: []config.Route{
		{Name: "orders", PathPrefix: "/api/orders", Backends: []string{orders.URL}},
		{Name: "users", PathPrefix: "/api/users", Backends: []string{users.URL}},
	}}
	gw, err := New(cfg, newTestMetrics())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/users/42", nil)
	gw.ServeHTTP(rec, req)

	if rec.Body.String() != "users-backend" {
		t.Fatalf("body = %q, want %q", rec.Body.String(), "users-backend")
	}
}

func TestGateway_HealthzAlwaysReturnsOK(t *testing.T) {
	backend := backendServer(t, "up")
	cfg := &config.Config{Routes: []config.Route{
		{
			Name:       "orders",
			PathPrefix: "/api/orders",
			Backends:   []string{backend.URL},
			RateLimit:  &config.RateLimit{RequestsPerSecond: 1, Burst: 1},
		},
	}}
	gw, err := New(cfg, newTestMetrics())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	for _, b := range gw.routes[0].pool.Backends() {
		b.SetHealthy(false)
	}

	for i := 0; i < 3; i++ {
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("call %d: status = %d, want %d", i, rec.Code, http.StatusOK)
		}
	}
}

func TestGateway_ReturnsNotFoundForUnmatchedPath(t *testing.T) {
	orders := backendServer(t, "orders-backend")
	cfg := &config.Config{Routes: []config.Route{
		{Name: "orders", PathPrefix: "/api/orders", Backends: []string{orders.URL}},
	}}
	gw, err := New(cfg, newTestMetrics())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nowhere", nil))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestGateway_LoadBalancesAcrossBackends(t *testing.T) {
	a := backendServer(t, "a")
	b := backendServer(t, "b")
	cfg := &config.Config{Routes: []config.Route{
		{Name: "orders", PathPrefix: "/api/orders", Backends: []string{a.URL, b.URL}},
	}}
	gw, err := New(cfg, newTestMetrics())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	hits := map[string]int{}
	for i := 0; i < 10; i++ {
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/orders", nil))
		hits[rec.Body.String()]++
	}

	if hits["a"] == 0 || hits["b"] == 0 {
		t.Fatalf("expected both backends to receive traffic, got %v", hits)
	}
	if hits["a"]+hits["b"] != 10 {
		t.Fatalf("expected 10 total hits, got %v", hits)
	}
}

func TestGateway_ReturnsBadGatewayWhenBackendUnreachable(t *testing.T) {
	cfg := &config.Config{Routes: []config.Route{
		{Name: "orders", PathPrefix: "/api/orders", Backends: []string{"http://127.0.0.1:1"}},
	}}
	gw, err := New(cfg, newTestMetrics())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/orders", nil))

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
}

func TestGateway_ReturnsServiceUnavailableWhenNoHealthyBackends(t *testing.T) {
	backend := backendServer(t, "up")
	cfg := &config.Config{Routes: []config.Route{
		{Name: "orders", PathPrefix: "/api/orders", Backends: []string{backend.URL}},
	}}
	gw, err := New(cfg, newTestMetrics())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	for _, b := range gw.routes[0].pool.Backends() {
		b.SetHealthy(false)
	}

	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/orders", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

func TestGateway_RateLimitReturns429WhenExceeded(t *testing.T) {
	backend := backendServer(t, "up")
	cfg := &config.Config{Routes: []config.Route{
		{
			Name:       "orders",
			PathPrefix: "/api/orders",
			Backends:   []string{backend.URL},
			RateLimit:  &config.RateLimit{RequestsPerSecond: 1, Burst: 1},
		},
	}}
	gw, err := New(cfg, newTestMetrics())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	first := httptest.NewRecorder()
	gw.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/api/orders", nil))
	if first.Code != http.StatusOK {
		t.Fatalf("first request status = %d, want %d", first.Code, http.StatusOK)
	}

	second := httptest.NewRecorder()
	gw.ServeHTTP(second, httptest.NewRequest(http.MethodGet, "/api/orders", nil))
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second request status = %d, want %d", second.Code, http.StatusTooManyRequests)
	}
}

func TestGateway_CircuitBreakerSkipsBackendAfterFailures(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(failing.Close)
	healthy := backendServer(t, "healthy")

	cfg := &config.Config{Routes: []config.Route{
		{
			Name:       "orders",
			PathPrefix: "/api/orders",
			Backends:   []string{failing.URL, healthy.URL},
			CircuitBreaker: &config.CircuitBreaker{
				FailureThreshold:    1,
				OpenDuration:        config.Duration{Duration: time.Hour},
				HalfOpenMaxRequests: 1,
			},
		},
	}}
	gw, err := New(cfg, newTestMetrics())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	seenHealthy := false
	for i := 0; i < 6; i++ {
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/orders", nil))
		if rec.Body.String() == "healthy" {
			seenHealthy = true
		}
	}
	if !seenHealthy {
		t.Fatal("expected at least one request to reach the healthy backend")
	}

	breaker := gw.routes[0].breakers[failing.URL]
	if breaker == nil {
		t.Fatal("expected a circuit breaker for the failing backend")
	}
	if breaker.State().String() != "open" {
		t.Fatalf("failing backend breaker state = %v, want open", breaker.State())
	}
}

func TestGateway_StatusReportsHealthAndBreakerState(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(failing.Close)

	cfg := &config.Config{Routes: []config.Route{
		{
			Name:       "orders",
			PathPrefix: "/api/orders",
			Backends:   []string{failing.URL},
			CircuitBreaker: &config.CircuitBreaker{
				FailureThreshold:    1,
				OpenDuration:        config.Duration{Duration: time.Hour},
				HalfOpenMaxRequests: 1,
			},
		},
	}}
	gw, err := New(cfg, newTestMetrics())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}

	gw.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/orders", nil))

	statuses := gw.Status()
	if len(statuses) != 1 || len(statuses[0].Backends) != 1 {
		t.Fatalf("Status() = %+v, want one route with one backend", statuses)
	}
	backend := statuses[0].Backends[0]
	if !backend.Healthy {
		t.Errorf("backend.Healthy = false, want true (health checker hasn't run yet)")
	}
	if backend.CircuitBreakerState != "open" {
		t.Errorf("backend.CircuitBreakerState = %q, want %q", backend.CircuitBreakerState, "open")
	}
}

func TestClientKey_PrefersHeaderWhenConfigured(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set("X-API-Key", "client-abc")

	if got := clientKey(req, "X-API-Key"); got != "client-abc" {
		t.Fatalf("clientKey = %q, want %q", got, "client-abc")
	}
}

func TestClientKey_FallsBackToRemoteIP(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.1:1234"

	if got := clientKey(req, "X-API-Key"); got != "10.0.0.1" {
		t.Fatalf("clientKey = %q, want %q", got, "10.0.0.1")
	}
}
