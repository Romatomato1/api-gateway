#!/usr/bin/env bash
# Walks through the gateway's core features against a running
# `docker compose up` stack: round-robin load balancing, health-check-based
# failover, per-client rate limiting, and circuit breaker tripping/recovery.
set -euo pipefail

GATEWAY=${GATEWAY:-http://localhost:8080}
BACKEND_1_ADMIN=${BACKEND_1_ADMIN:-http://localhost:8091}
METRICS=${METRICS:-http://localhost:9091/metrics}

bold() { printf '\n\033[1m%s\033[0m\n' "$1"; }

set_backend_1_mode() {
	curl -s -X POST "$BACKEND_1_ADMIN/admin/mode" -d "{\"mode\":\"$1\"}" >/dev/null
}

bold "1. Round-robin load balancing across 3 backends"
declare -A hits
for _ in $(seq 1 9); do
	backend=$(curl -s "$GATEWAY/api/orders" | grep -o '"backend":"[^"]*"' | cut -d'"' -f4)
	hits["$backend"]=$(( ${hits["$backend"]:-0} + 1 ))
done
for backend in "${!hits[@]}"; do
	echo "  $backend: ${hits[$backend]} requests"
done

bold "2. Health checking: taking backend-1 down"
set_backend_1_mode down
echo "  backend-1 set to 'down'; waiting for the health checker to notice (~9s)..."
sleep 9
echo "  requests now (backend-1 should be absent):"
for _ in $(seq 1 6); do
	curl -s "$GATEWAY/api/orders" | grep -o '"backend":"[^"]*"'
done
echo "  restoring backend-1..."
set_backend_1_mode healthy
sleep 9
echo "  requests now (backend-1 should be back):"
for _ in $(seq 1 6); do
	curl -s "$GATEWAY/api/orders" | grep -o '"backend":"[^"]*"'
done

bold "3. Rate limiting: config allows 5 req/s with a burst of 10"
codes=""
for _ in $(seq 1 15); do
	code=$(curl -s -o /dev/null -w "%{http_code}" "$GATEWAY/api/orders")
	codes="$codes $code"
done
echo "  status codes:$codes"
echo "  (some 429s expected once the burst is exhausted)"

bold "4. Circuit breaker: making backend-1 fail on every request"
set_backend_1_mode failing
echo "  sending requests until the breaker trips (failure_threshold: 3 consecutive failures on backend-1 specifically)..."
for _ in $(seq 1 15); do
	curl -s -o /dev/null "$GATEWAY/api/orders"
	sleep 0.2
done
state=$(curl -s "$METRICS" | grep 'gateway_circuit_breaker_state{backend="http://backend-1:8081"' | awk '{print $2}')
echo "  backend-1 circuit breaker state: $state (0=closed, 1=open, 2=half-open)"
echo "  requests now skip backend-1 without waiting on its failures:"
for _ in $(seq 1 6); do
	curl -s "$GATEWAY/api/orders" | grep -o '"backend":"[^"]*"\|simulated failure'
done
echo "  restoring backend-1 (breaker reopens to trial requests after open_duration: 10s)..."
set_backend_1_mode healthy

bold "Demo complete."
