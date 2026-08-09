// Package gateway wires routing, load balancing, health checking, rate
// limiting, circuit breaking, and metrics together into a single HTTP
// handler that reverse-proxies requests to the configured backends.
package gateway

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Romatomato1/api-gateway/internal/balancer"
	"github.com/Romatomato1/api-gateway/internal/circuitbreaker"
	"github.com/Romatomato1/api-gateway/internal/config"
	"github.com/Romatomato1/api-gateway/internal/healthcheck"
	"github.com/Romatomato1/api-gateway/internal/metrics"
	"github.com/Romatomato1/api-gateway/internal/ratelimit"
)

// rateLimiterCleanupInterval and rateLimiterStaleAfter bound how long an
// idle client's rate-limit bucket sticks around in memory.
const (
	rateLimiterCleanupInterval = time.Minute
	rateLimiterStaleAfter      = 10 * time.Minute
	metricsSyncInterval        = 2 * time.Second
)

// Gateway routes incoming requests to the matching route's backend pool and
// proxies them, applying that route's rate limit and each backend's
// circuit breaker along the way.
type Gateway struct {
	routes  []*routeHandler
	metrics *metrics.Metrics
	checker *healthcheck.Checker
}

type routeHandler struct {
	cfg      config.Route
	pool     *balancer.Pool
	proxies  map[string]*httputil.ReverseProxy
	breakers map[string]*circuitbreaker.Breaker
	limiter  *ratelimit.Limiter
}

// New builds a Gateway from cfg, one routeHandler per route, sorted so that
// requests are matched against the longest (most specific) path prefix
// first.
func New(cfg *config.Config, m *metrics.Metrics) (*Gateway, error) {
	g := &Gateway{
		metrics: m,
		checker: healthcheck.New(nil),
	}

	for _, routeCfg := range cfg.Routes {
		rh, err := newRouteHandler(routeCfg)
		if err != nil {
			return nil, err
		}
		g.routes = append(g.routes, rh)
	}

	sort.Slice(g.routes, func(i, j int) bool {
		return len(g.routes[i].cfg.PathPrefix) > len(g.routes[j].cfg.PathPrefix)
	})

	return g, nil
}

func newRouteHandler(cfg config.Route) (*routeHandler, error) {
	rh := &routeHandler{
		cfg:      cfg,
		pool:     balancer.NewPool(cfg.Backends),
		proxies:  make(map[string]*httputil.ReverseProxy, len(cfg.Backends)),
		breakers: make(map[string]*circuitbreaker.Breaker, len(cfg.Backends)),
	}

	for _, backend := range cfg.Backends {
		target, err := url.Parse(backend)
		if err != nil {
			return nil, fmt.Errorf("route %q: invalid backend URL %q: %w", cfg.Name, backend, err)
		}
		rh.proxies[backend] = newReverseProxy(target)

		if cfg.CircuitBreaker != nil {
			rh.breakers[backend] = circuitbreaker.New(
				cfg.CircuitBreaker.FailureThreshold,
				cfg.CircuitBreaker.OpenDuration.Duration,
				cfg.CircuitBreaker.HalfOpenMaxRequests,
			)
		}
	}

	if cfg.RateLimit != nil {
		rh.limiter = ratelimit.New(cfg.RateLimit.RequestsPerSecond, cfg.RateLimit.Burst)
	}

	return rh, nil
}

// proxyOutcome carries a request's low-level transport failure (connection
// refused, timeout, etc.) out of httputil.ReverseProxy's ErrorHandler,
// which otherwise has no return value to report failure back to the
// caller of ServeHTTP.
type proxyOutcome struct {
	failed atomic.Bool
}

type outcomeContextKey struct{}

func newReverseProxy(target *url.URL) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = target.Scheme
			req.URL.Host = target.Host
			req.Host = target.Host
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if outcome, ok := r.Context().Value(outcomeContextKey{}).(*proxyOutcome); ok {
				outcome.failed.Store(true)
			}
			w.WriteHeader(http.StatusBadGateway)
		},
	}
}

// selfHealthzPath is the gateway's own liveness endpoint, distinct from any
// route's backend health_check.path: it reports whether the gateway process
// itself is up, unaffected by rate limits or backend state, so a hosting
// platform's health probe never gets caught by a route's rate limiter.
const selfHealthzPath = "/healthz"

// ServeHTTP answers its own liveness check at selfHealthzPath, otherwise
// matches the request to a route, applies that route's rate limit, then
// tries backends from the route's pool (skipping any whose circuit breaker
// is open) until one accepts the request or none remain.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == selfHealthzPath {
		w.WriteHeader(http.StatusOK)
		return
	}

	route := g.match(r.URL.Path)
	if route == nil {
		http.NotFound(w, r)
		return
	}

	if route.limiter != nil {
		key := clientKey(r, route.cfg.RateLimit.APIKeyHeader)
		if !route.limiter.Allow(key) {
			g.metrics.IncRateLimited(route.cfg.Name)
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
	}

	attempts := len(route.cfg.Backends)
	if attempts == 0 {
		attempts = 1
	}

	for i := 0; i < attempts; i++ {
		backend, err := route.pool.Next()
		if err != nil {
			http.Error(w, "no healthy backends available", http.StatusServiceUnavailable)
			return
		}

		breaker := route.breakers[backend.Address]
		if breaker != nil && !breaker.Allow() {
			continue
		}

		g.forward(w, r, route, backend, breaker)
		return
	}

	http.Error(w, "no backends available: all circuit breakers open", http.StatusServiceUnavailable)
}

func (g *Gateway) forward(w http.ResponseWriter, r *http.Request, route *routeHandler, backend *balancer.Backend, breaker *circuitbreaker.Breaker) {
	proxy := route.proxies[backend.Address]
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	outcome := &proxyOutcome{}
	ctx := context.WithValue(r.Context(), outcomeContextKey{}, outcome)

	start := time.Now()
	proxy.ServeHTTP(rec, r.WithContext(ctx))
	duration := time.Since(start)

	success := !outcome.failed.Load() && rec.status < http.StatusInternalServerError
	if breaker != nil {
		breaker.RecordResult(success)
	}
	g.metrics.ObserveRequest(route.cfg.Name, backend.Address, rec.status, duration.Seconds())
}

func (g *Gateway) match(path string) *routeHandler {
	for _, route := range g.routes {
		if strings.HasPrefix(path, route.cfg.PathPrefix) {
			return route
		}
	}
	return nil
}

// clientKey identifies the caller for rate limiting: the value of
// headerName if it's set and present on the request, otherwise the
// caller's IP address.
func clientKey(r *http.Request, headerName string) string {
	if headerName != "" {
		if v := r.Header.Get(headerName); v != "" {
			return v
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// statusRecorder captures the status code written by the wrapped
// ResponseWriter so it can be reported to metrics and the circuit breaker
// after the proxy has finished streaming the response.
type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if !r.wroteHeader {
		r.status = status
		r.wroteHeader = true
	}
	r.ResponseWriter.WriteHeader(status)
}

// Start launches the background goroutines that keep the gateway's health
// state and metrics current: one health-check loop per backend, a
// rate-limiter cleanup loop per rate-limited route, and a periodic metrics
// sync. It returns immediately; the goroutines run until ctx is canceled.
func (g *Gateway) Start(ctx context.Context) {
	for _, route := range g.routes {
		hc := route.cfg.HealthCheck
		for _, backend := range route.pool.Backends() {
			go g.checker.Run(ctx, backend, hc.Path, hc.Interval.Duration, hc.Timeout.Duration, hc.UnhealthyThreshold, hc.HealthyThreshold)
		}
		if route.limiter != nil {
			go route.limiter.RunCleanup(ctx, rateLimiterCleanupInterval, rateLimiterStaleAfter)
		}
	}
	go g.syncMetrics(ctx)
}

func (g *Gateway) syncMetrics(ctx context.Context) {
	ticker := time.NewTicker(metricsSyncInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			g.reportMetrics()
		}
	}
}

func (g *Gateway) reportMetrics() {
	for _, route := range g.routes {
		for _, backend := range route.pool.Backends() {
			g.metrics.SetBackendHealthy(route.cfg.Name, backend.Address, backend.Healthy())
			if breaker, ok := route.breakers[backend.Address]; ok {
				g.metrics.SetCircuitBreakerState(route.cfg.Name, backend.Address, breaker.State())
			}
		}
	}
}

// BackendStatus is a point-in-time snapshot of one backend's health and
// circuit breaker state, for introspection (e.g. a status endpoint or demo
// UI) without scraping /metrics.
type BackendStatus struct {
	Address             string `json:"address"`
	Healthy             bool   `json:"healthy"`
	CircuitBreakerState string `json:"circuit_breaker_state,omitempty"`
}

// RouteStatus is a snapshot of one route's backends.
type RouteStatus struct {
	Name     string          `json:"name"`
	Backends []BackendStatus `json:"backends"`
}

// Status returns a snapshot of every route's backends: current health (as
// last observed by the health checker) and circuit breaker state (if the
// route has one configured).
func (g *Gateway) Status() []RouteStatus {
	statuses := make([]RouteStatus, 0, len(g.routes))
	for _, route := range g.routes {
		rs := RouteStatus{Name: route.cfg.Name}
		for _, backend := range route.pool.Backends() {
			bs := BackendStatus{Address: backend.Address, Healthy: backend.Healthy()}
			if breaker, ok := route.breakers[backend.Address]; ok {
				bs.CircuitBreakerState = breaker.State().String()
			}
			rs.Backends = append(rs.Backends, bs)
		}
		statuses = append(statuses, rs)
	}
	return statuses
}
