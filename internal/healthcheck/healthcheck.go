// Package healthcheck periodically probes each backend in a route's pool
// and updates its health state once enough consecutive successes or
// failures have accumulated to cross the route's configured thresholds.
package healthcheck

import (
	"context"
	"net/http"
	"time"

	"github.com/Romatomato1/api-gateway/internal/balancer"
)

// Checker probes backends over HTTP. The zero value is not usable; use New.
type Checker struct {
	client *http.Client
}

// New creates a Checker. If client is nil, http.DefaultClient is used;
// callers normally pass a client whose Timeout is left at zero, since each
// probe applies its own per-request timeout via context.
func New(client *http.Client) *Checker {
	if client == nil {
		client = http.DefaultClient
	}
	return &Checker{client: client}
}

// Run probes backend at path on the given interval until ctx is canceled,
// flipping backend's health once consecutive successes or failures reach
// healthyThreshold or unhealthyThreshold respectively. It blocks until ctx
// is done, so callers should run it in its own goroutine.
func (c *Checker) Run(ctx context.Context, backend *balancer.Backend, path string, interval, timeout time.Duration, unhealthyThreshold, healthyThreshold int) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	tracker := &thresholdTracker{healthy: backend.Healthy()}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ok := c.probe(ctx, backend.Address+path, timeout)
			if flipped, healthy := tracker.record(ok, unhealthyThreshold, healthyThreshold); flipped {
				backend.SetHealthy(healthy)
			}
		}
	}
}

// probe issues a single GET request and reports whether it succeeded, i.e.
// completed within timeout with a 2xx status code.
func (c *Checker) probe(ctx context.Context, url string, timeout time.Duration) bool {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()

	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

// thresholdTracker converts a stream of individual probe results into
// health-state flips once consecutive_successes or consecutive_failures
// crosses its threshold. Consecutive counts reset whenever a result
// contradicts the run in progress.
type thresholdTracker struct {
	healthy    bool
	successRun int
	failureRun int
}

// record processes one probe result and reports whether the tracked health
// state flipped, along with the (possibly updated) health state.
func (t *thresholdTracker) record(ok bool, unhealthyThreshold, healthyThreshold int) (flipped bool, healthy bool) {
	if ok {
		t.failureRun = 0
		t.successRun++
		if !t.healthy && t.successRun >= healthyThreshold {
			t.healthy = true
			t.successRun = 0
			return true, true
		}
		return false, t.healthy
	}

	t.successRun = 0
	t.failureRun++
	if t.healthy && t.failureRun >= unhealthyThreshold {
		t.healthy = false
		t.failureRun = 0
		return true, false
	}
	return false, t.healthy
}
