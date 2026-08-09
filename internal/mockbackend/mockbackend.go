// Package mockbackend implements the demo backend used by both the
// docker-compose stack (cmd/mock-backend, one process per replica) and the
// single-container hosted demo (cmd/demo-server, multiple in-process
// instances): it answers requests with its own name so load balancing is
// visible, and its behavior can be flipped at runtime via /admin/mode to
// demonstrate health checking and circuit breaking without restarting
// anything.
package mockbackend

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"time"
)

// Mode controls how a backend responds: "healthy", "down" (fails its own
// health check), "failing" (health check passes but every request 500s),
// or "slow" (every request takes 3s, to demo timeouts). atomic.Value
// holding a string is overkill for one word, but keeps reads/writes
// data-race free without a mutex.
type Mode struct {
	value atomic.Value
}

// NewMode creates a Mode starting out healthy.
func NewMode() *Mode {
	m := &Mode{}
	m.value.Store("healthy")
	return m
}

func (m *Mode) Get() string      { return m.value.Load().(string) }
func (m *Mode) Set(value string) { m.value.Store(value) }

// ValidModes are the mode values NewHandler's /admin/mode (and any other
// caller setting a Mode directly, such as the demo-server's admin API)
// accepts.
var ValidModes = map[string]bool{
	"healthy": true,
	"down":    true,
	"failing": true,
	"slow":    true,
}

// NewHandler builds the mock backend's HTTP handler: /healthz, /admin/mode,
// and a catch-all that echoes name and reacts to the current Mode.
func NewHandler(name string, m *Mode) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if m.Get() == "down" {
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
			if !ValidModes[body.Mode] {
				http.Error(w, "mode must be healthy, down, failing, or slow", http.StatusBadRequest)
				return
			}
			m.Set(body.Mode)
		}
		json.NewEncoder(w).Encode(map[string]string{"mode": m.Get()})
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch m.Get() {
		case "down", "failing":
			http.Error(w, name+": simulated failure", http.StatusInternalServerError)
			return
		case "slow":
			time.Sleep(3 * time.Second)
		}
		json.NewEncoder(w).Encode(map[string]string{
			"backend": name,
			"path":    r.URL.Path,
		})
	})

	return mux
}
