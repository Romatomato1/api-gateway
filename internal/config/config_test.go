package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeTempConfig(t *testing.T, contents string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("failed to write temp config: %v", err)
	}
	return path
}

func TestLoad_ParsesRouteWithAllSections(t *testing.T) {
	path := writeTempConfig(t, `
listen_addr: ":9090"
routes:
  - name: orders
    path_prefix: /api/orders
    backends:
      - http://backend-1:9001
      - http://backend-2:9001
    health_check:
      path: /healthz
      interval: 3s
      timeout: 1s
      unhealthy_threshold: 3
      healthy_threshold: 2
    rate_limit:
      requests_per_second: 5
      burst: 10
    circuit_breaker:
      failure_threshold: 4
      open_duration: 15s
      half_open_max_requests: 2
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	if cfg.ListenAddr != ":9090" {
		t.Errorf("ListenAddr = %q, want %q", cfg.ListenAddr, ":9090")
	}
	if len(cfg.Routes) != 1 {
		t.Fatalf("len(Routes) = %d, want 1", len(cfg.Routes))
	}

	route := cfg.Routes[0]
	if len(route.Backends) != 2 {
		t.Errorf("len(Backends) = %d, want 2", len(route.Backends))
	}
	if route.HealthCheck.Interval.Duration != 3*time.Second {
		t.Errorf("HealthCheck.Interval = %v, want 3s", route.HealthCheck.Interval.Duration)
	}
	if route.RateLimit == nil || route.RateLimit.RequestsPerSecond != 5 {
		t.Errorf("RateLimit.RequestsPerSecond = %v, want 5", route.RateLimit)
	}
	if route.CircuitBreaker == nil || route.CircuitBreaker.OpenDuration.Duration != 15*time.Second {
		t.Errorf("CircuitBreaker.OpenDuration = %v, want 15s", route.CircuitBreaker)
	}
}

func TestLoad_AppliesDefaultsWhenOmitted(t *testing.T) {
	path := writeTempConfig(t, `
routes:
  - name: minimal
    path_prefix: /api/minimal
    backends:
      - http://backend:9001
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	if cfg.ListenAddr != ":8080" {
		t.Errorf("ListenAddr default = %q, want %q", cfg.ListenAddr, ":8080")
	}
	route := cfg.Routes[0]
	if route.HealthCheck.Path != "/healthz" {
		t.Errorf("HealthCheck.Path default = %q, want /healthz", route.HealthCheck.Path)
	}
	if route.HealthCheck.Interval.Duration != 5*time.Second {
		t.Errorf("HealthCheck.Interval default = %v, want 5s", route.HealthCheck.Interval.Duration)
	}
	if route.RateLimit != nil {
		t.Errorf("RateLimit should be nil when omitted, got %+v", route.RateLimit)
	}
}

func TestLoad_RejectsEmptyRoutes(t *testing.T) {
	path := writeTempConfig(t, `listen_addr: ":8080"`)

	if _, err := Load(path); err == nil {
		t.Fatal("expected error for config with no routes, got nil")
	}
}

func TestLoad_RejectsDuplicatePathPrefix(t *testing.T) {
	path := writeTempConfig(t, `
routes:
  - name: a
    path_prefix: /api/dup
    backends: ["http://a:9001"]
  - name: b
    path_prefix: /api/dup
    backends: ["http://b:9001"]
`)

	if _, err := Load(path); err == nil {
		t.Fatal("expected error for duplicate path_prefix, got nil")
	}
}

func TestLoad_RejectsRouteWithNoBackends(t *testing.T) {
	path := writeTempConfig(t, `
routes:
  - name: empty
    path_prefix: /api/empty
    backends: []
`)

	if _, err := Load(path); err == nil {
		t.Fatal("expected error for route with no backends, got nil")
	}
}

func TestLoad_MissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "does-not-exist.yaml")); err == nil {
		t.Fatal("expected error for missing file, got nil")
	}
}
