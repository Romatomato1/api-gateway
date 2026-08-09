// Package config loads and validates the gateway's YAML configuration:
// listen address plus a set of routes, each with its own backend pool,
// health check, rate limit, and circuit breaker settings.
package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// Duration wraps time.Duration so config files can use human-friendly
// strings like "3s" or "500ms" instead of raw nanosecond integers.
type Duration struct {
	time.Duration
}

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	parsed, err := time.ParseDuration(value.Value)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", value.Value, err)
	}
	d.Duration = parsed
	return nil
}

type Config struct {
	ListenAddr string  `yaml:"listen_addr"`
	Routes     []Route `yaml:"routes"`
}

type Route struct {
	Name           string          `yaml:"name"`
	PathPrefix     string          `yaml:"path_prefix"`
	Backends       []string        `yaml:"backends"`
	HealthCheck    HealthCheck     `yaml:"health_check"`
	RateLimit      *RateLimit      `yaml:"rate_limit"`
	CircuitBreaker *CircuitBreaker `yaml:"circuit_breaker"`
}

type HealthCheck struct {
	Path               string   `yaml:"path"`
	Interval           Duration `yaml:"interval"`
	Timeout            Duration `yaml:"timeout"`
	UnhealthyThreshold int      `yaml:"unhealthy_threshold"`
	HealthyThreshold   int      `yaml:"healthy_threshold"`
}

// RateLimit is per-client (identified by remote IP, or by the value of
// APIKeyHeader if set), enforced independently for each route.
type RateLimit struct {
	RequestsPerSecond float64 `yaml:"requests_per_second"`
	Burst             int     `yaml:"burst"`
	APIKeyHeader      string  `yaml:"api_key_header"`
}

// CircuitBreaker settings are applied independently to each backend in the
// route's pool, so one failing backend can't take down the others.
type CircuitBreaker struct {
	FailureThreshold    int      `yaml:"failure_threshold"`
	OpenDuration        Duration `yaml:"open_duration"`
	HalfOpenMaxRequests int      `yaml:"half_open_max_requests"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading config file: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing config file: %w", err)
	}

	applyDefaults(&cfg)

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	return &cfg, nil
}

func applyDefaults(cfg *Config) {
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = ":8080"
	}
	for i := range cfg.Routes {
		route := &cfg.Routes[i]
		if route.HealthCheck.Path == "" {
			route.HealthCheck.Path = "/healthz"
		}
		if route.HealthCheck.Interval.Duration == 0 {
			route.HealthCheck.Interval.Duration = 5 * time.Second
		}
		if route.HealthCheck.Timeout.Duration == 0 {
			route.HealthCheck.Timeout.Duration = 2 * time.Second
		}
		if route.HealthCheck.UnhealthyThreshold == 0 {
			route.HealthCheck.UnhealthyThreshold = 2
		}
		if route.HealthCheck.HealthyThreshold == 0 {
			route.HealthCheck.HealthyThreshold = 2
		}
		if route.CircuitBreaker != nil {
			if route.CircuitBreaker.FailureThreshold == 0 {
				route.CircuitBreaker.FailureThreshold = 5
			}
			if route.CircuitBreaker.OpenDuration.Duration == 0 {
				route.CircuitBreaker.OpenDuration.Duration = 10 * time.Second
			}
			if route.CircuitBreaker.HalfOpenMaxRequests == 0 {
				route.CircuitBreaker.HalfOpenMaxRequests = 1
			}
		}
	}
}

func (c *Config) Validate() error {
	if len(c.Routes) == 0 {
		return fmt.Errorf("at least one route is required")
	}
	seenPrefixes := make(map[string]bool)
	for _, route := range c.Routes {
		if route.PathPrefix == "" {
			return fmt.Errorf("route %q: path_prefix is required", route.Name)
		}
		if seenPrefixes[route.PathPrefix] {
			return fmt.Errorf("duplicate path_prefix %q", route.PathPrefix)
		}
		seenPrefixes[route.PathPrefix] = true

		if len(route.Backends) == 0 {
			return fmt.Errorf("route %q: at least one backend is required", route.Name)
		}
		if route.RateLimit != nil && route.RateLimit.RequestsPerSecond <= 0 {
			return fmt.Errorf("route %q: rate_limit.requests_per_second must be > 0", route.Name)
		}
	}
	return nil
}
