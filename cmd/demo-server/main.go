// Command demo-server packages the whole demo — three mock backends plus
// the gateway in front of them — into a single process listening on one
// port, so it can be deployed as one free-tier web service (Render et al.
// only forward one public port per service, and free plans typically don't
// offer private networking between separate services). The backends run
// in-process on localhost ports the gateway is configured to route to;
// /metrics is mounted alongside the proxy so Prometheus metrics stay
// visible without hosting a separate Prometheus/Grafana stack.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Romatomato1/api-gateway/internal/config"
	"github.com/Romatomato1/api-gateway/internal/gateway"
	"github.com/Romatomato1/api-gateway/internal/metrics"
	"github.com/Romatomato1/api-gateway/internal/mockbackend"
	"github.com/prometheus/client_golang/prometheus"
)

const shutdownTimeout = 10 * time.Second

// backendAddrs are the in-process backends' localhost listen addresses;
// the gateway's config below must reference these same addresses.
var backendAddrs = []string{"127.0.0.1:18081", "127.0.0.1:18082", "127.0.0.1:18083"}

//go:embed static
var staticFiles embed.FS

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	backendServers, backendModes := startBackends()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		for _, s := range backendServers {
			s.Shutdown(shutdownCtx)
		}
	}()

	cfg := demoConfig()

	m := metrics.New(prometheus.DefaultRegisterer)
	gw, err := gateway.New(cfg, m)
	if err != nil {
		return err
	}
	gw.Start(ctx)

	mux := http.NewServeMux()
	mux.Handle("/metrics", metrics.Handler())
	mux.Handle("/demo/", http.StripPrefix("/demo", demoHandler(gw, backendModes)))
	// The gateway itself has no route for "/" (only /api, /healthz, /metrics,
	// /demo), so the bare hosting URL — the first thing anyone visiting the
	// live demo naturally tries — would otherwise 404. Send it to /demo/.
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/demo/", http.StatusFound)
	})
	mux.Handle("/", gw)

	server := &http.Server{Addr: cfg.ListenAddr, Handler: mux}
	go func() {
		log.Printf("demo-server listening on %s", cfg.ListenAddr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown error: %v", err)
	}

	return nil
}

// startBackends launches the three in-process mock backends and returns
// their servers (so the caller can shut them down on exit) and their Mode
// objects keyed by name (so the demo admin API can flip them at runtime).
func startBackends() ([]*http.Server, map[string]*mockbackend.Mode) {
	names := []string{"backend-1", "backend-2", "backend-3"}
	servers := make([]*http.Server, len(names))
	modes := make(map[string]*mockbackend.Mode, len(names))

	for i, name := range names {
		mode := mockbackend.NewMode()
		modes[name] = mode

		handler := mockbackend.NewHandler(name, mode)
		server := &http.Server{Addr: backendAddrs[i], Handler: handler}
		servers[i] = server

		go func() {
			if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("%s error: %v", name, err)
			}
		}()
	}

	return servers, modes
}

// demoHandler serves the static demo page plus a small JSON admin API used
// by that page: GET /status (the gateway's current view of each backend)
// and POST /mode (flip a named backend's Mode at runtime). Paths here are
// relative to the "/demo" prefix the caller strips before routing here.
func demoHandler(gw *gateway.Gateway, modes map[string]*mockbackend.Mode) http.Handler {
	mux := http.NewServeMux()

	staticSub, err := fs.Sub(staticFiles, "static")
	if err != nil {
		log.Fatalf("embedding static demo page: %v", err)
	}
	fileServer := http.FileServer(http.FS(staticSub))
	mux.Handle("/", fileServer)

	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(gw.Status())
	})

	mux.HandleFunc("/mode", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Backend string `json:"backend"`
			Mode    string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mode, ok := modes[body.Backend]
		if !ok {
			http.Error(w, "unknown backend", http.StatusBadRequest)
			return
		}
		if !mockbackend.ValidModes[body.Mode] {
			http.Error(w, "mode must be healthy, down, failing, or slow", http.StatusBadRequest)
			return
		}
		mode.Set(body.Mode)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"backend": body.Backend, "mode": body.Mode})
	})

	return mux
}

// demoConfig mirrors config.yaml but is built in code, and listens on
// $PORT (the port hosting platforms like Render assign) instead of a fixed
// address.
func demoConfig() *config.Config {
	backends := make([]string, len(backendAddrs))
	for i, addr := range backendAddrs {
		backends[i] = "http://" + addr
	}

	listenAddr := ":8080"
	if port := os.Getenv("PORT"); port != "" {
		listenAddr = ":" + port
	}

	return &config.Config{
		ListenAddr: listenAddr,
		Routes: []config.Route{
			{
				Name:       "demo",
				PathPrefix: "/api",
				Backends:   backends,
				HealthCheck: config.HealthCheck{
					Path:               "/healthz",
					Interval:           config.Duration{Duration: 3 * time.Second},
					Timeout:            config.Duration{Duration: 1 * time.Second},
					UnhealthyThreshold: 2,
					HealthyThreshold:   2,
				},
				RateLimit: &config.RateLimit{
					RequestsPerSecond: 5,
					Burst:             10,
				},
				CircuitBreaker: &config.CircuitBreaker{
					FailureThreshold:    3,
					OpenDuration:        config.Duration{Duration: 10 * time.Second},
					HalfOpenMaxRequests: 1,
				},
			},
		},
	}
}
