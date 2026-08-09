// Command mock-backend is a small HTTP server used to demo the gateway: it
// answers requests with its own name so load-balancing across replicas is
// visible, and its behavior can be flipped at runtime via /admin/mode to
// demonstrate health checking and circuit breaking without restarting
// anything.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"sync/atomic"
	"time"
)

// mode controls how the backend responds. atomic.Value holding a string is
// overkill for one word, but keeps reads/writes to the shared mode
// data-race free without a mutex.
type mode struct {
	value atomic.Value
}

func newMode() *mode {
	m := &mode{}
	m.value.Store("healthy")
	return m
}

func (m *mode) get() string      { return m.value.Load().(string) }
func (m *mode) set(value string) { m.value.Store(value) }

func main() {
	name := flag.String("name", envOr("BACKEND_NAME", "backend"), "identifier returned in responses")
	addr := flag.String("addr", envOr("BACKEND_ADDR", ":8081"), "address to listen on")
	flag.Parse()

	m := newMode()
	mux := http.NewServeMux()

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if m.get() == "down" {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/admin/mode", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var body struct {
				Mode string `json:"mode"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			switch body.Mode {
			case "healthy", "down", "failing", "slow":
				m.set(body.Mode)
			default:
				http.Error(w, "mode must be healthy, down, failing, or slow", http.StatusBadRequest)
				return
			}
		}
		json.NewEncoder(w).Encode(map[string]string{"mode": m.get()})
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch m.get() {
		case "down", "failing":
			http.Error(w, *name+": simulated failure", http.StatusInternalServerError)
			return
		case "slow":
			time.Sleep(3 * time.Second)
		}
		json.NewEncoder(w).Encode(map[string]string{
			"backend": *name,
			"path":    r.URL.Path,
		})
	})

	log.Printf("mock-backend %q listening on %s", *name, *addr)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatal(err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
