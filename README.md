# api-gateway

[![CI](https://github.com/Romatomato1/api-gateway/actions/workflows/ci.yml/badge.svg)](https://github.com/Romatomato1/api-gateway/actions/workflows/ci.yml)

A reverse proxy / API gateway written in Go from scratch (no third-party proxy or
gateway framework): round-robin load balancing, active health checking, per-client
rate limiting, and per-backend circuit breaking, all wired to Prometheus metrics and
a Grafana dashboard.

**[Try the live demo](https://api-gateway-demo-gsy2.onrender.com/demo/)** — flip a backend to
"failing" or "down" and watch the gateway route around it in real time. (Free-tier hosting:
if it's been idle, the first request can take up to a minute to wake it back up.)

![Grafana dashboard showing request rate, latency, backend health, and circuit breaker state](screenshots/grafana-dashboard.jpg)

## Why

Production API gateways (Kong, Envoy, Traefik) bundle these same four concerns —
routing, load balancing, health-aware failover, and backpressure — behind a lot of
configuration surface. Building a small one from first principles was a way to
understand what each piece is actually doing: why a circuit breaker needs a
half-open state instead of just flipping back to closed, why rate limiting has to be
per-client rather than global, why health checks and circuit breakers are two
different mechanisms even though they both stop traffic to a bad backend (one reacts
to the backend being unreachable, the other reacts to it being reachable but failing
requests).

## How it works

```mermaid
flowchart LR
    client[Client] --> gw[Gateway :8080]
    gw -->|route by path prefix| rl{Rate limiter<br/>per client}
    rl -->|429| client
    rl -->|allowed| lb[Load balancer<br/>round-robin, skips unhealthy]
    lb --> cb{Circuit breaker<br/>per backend}
    cb -->|open: skip| lb
    cb -->|closed / half-open| b1[backend-1]
    cb -->|closed / half-open| b2[backend-2]
    cb -->|closed / half-open| b3[backend-3]
    hc[Health checker] -.probes /healthz.-> b1
    hc -.probes /healthz.-> b2
    hc -.probes /healthz.-> b3
    gw -.metrics.-> prom[Prometheus :9090]
    prom --> graf[Grafana :3000]
```

1. **Routing** matches the request path against each configured route's
   `path_prefix`, longest prefix wins.
2. **Rate limiting** (optional per route) checks a per-client token bucket, keyed by
   remote IP or by a configurable API key header. Exceeding it returns `429`.
3. **Load balancing** picks the next backend from the route's pool in round-robin
   order, skipping any backend the health checker has marked unhealthy.
4. **Circuit breaking** (optional per route, one breaker per backend) skips a
   backend that's been failing, without waiting for the health checker's next probe.
   Closed → Open after N consecutive failures; Open → Half-Open after a cooldown;
   Half-Open → Closed on a successful trial request, or back to Open on failure.
5. The request is reverse-proxied to the chosen backend; the response status and
   latency are recorded for both Prometheus and the circuit breaker.

Health checking and circuit breaking are deliberately separate mechanisms: the
health checker asks "can I reach `/healthz`?" on a timer, independent of real
traffic; the circuit breaker asks "have recent *actual requests* to this backend
been failing?" and reacts immediately, without waiting for the next probe. See
[docs/circuit-breakers-vs-health-checks.md](docs/circuit-breakers-vs-health-checks.md)
for the full reasoning, including the failure cases each one catches that the other
misses, and why half-open needs a concurrency limit rather than a single trial request.

## Packages

| Package | Responsibility |
|---|---|
| `internal/config` | Loads and validates the YAML config: routes, backends, health check, rate limit, and circuit breaker settings, with sensible defaults. |
| `internal/balancer` | Round-robin backend selection, skipping unhealthy backends. |
| `internal/healthcheck` | Background probing of each backend's health endpoint; flips health state after consecutive successes/failures cross a threshold. |
| `internal/ratelimit` | Per-client token-bucket rate limiting (`golang.org/x/time/rate`) with stale-entry cleanup. |
| `internal/circuitbreaker` | Closed / Open / Half-Open state machine, one instance per backend. |
| `internal/metrics` | Prometheus collectors for request counts, latency, backend health, circuit breaker state, and rate-limit rejections. |
| `internal/gateway` | Wires the above into an `http.Handler`: routing, then rate limit, then load-balance + circuit-break, then reverse proxy. Also exposes `Status()`, a JSON-friendly snapshot of each backend's health and circuit breaker state. |
| `internal/mockbackend` | The demo backend's HTTP handler — behavior (healthy / down / failing / slow) can be flipped at runtime via `/admin/mode` to show health checking and circuit breaking without restarting anything. |
| `cmd/mock-backend` | Runs one `mockbackend` instance as its own process — one container per replica in the docker-compose stack. |
| `cmd/demo-server` | Runs the gateway plus three in-process `mockbackend` instances in a single binary, for hosting on a single free-tier web service. See [The hosted demo](#the-hosted-demo). |

Every package above has its own unit tests; `internal/gateway`'s tests spin up real
`httptest` backends and exercise the full request path (routing, load balancing,
rate limiting, circuit breaking, and proxy failure handling) together.

## Configuration

Routes are defined in a YAML file (see [`config.yaml`](config.yaml) for the demo
stack's config):

```yaml
listen_addr: ":8080"

routes:
  - name: demo
    path_prefix: /api
    backends:
      - http://backend-1:8081
      - http://backend-2:8081
      - http://backend-3:8081
    health_check:
      path: /healthz
      interval: 3s
      timeout: 1s
      unhealthy_threshold: 2
      healthy_threshold: 2
    rate_limit:
      requests_per_second: 5
      burst: 10
    circuit_breaker:
      failure_threshold: 3
      open_duration: 10s
      half_open_max_requests: 1
```

`rate_limit` and `circuit_breaker` are optional per route; omit either to disable it
for that route. `health_check` always applies, with defaults if omitted.

## The hosted demo

The live demo linked above runs `cmd/demo-server`, a variant packaged for single-instance
free-tier hosting: it bundles the gateway and all three backends into one process
(backends listen on localhost, unreachable from outside), since most free hosting tiers
forward only one public port per service and don't offer private networking between
separate services. It serves the same `internal/gateway` used everywhere else, plus a
small static page + JSON admin API (`cmd/demo-server/static`, mounted at `/demo`) so a
backend's mode can be flipped from the browser instead of curl.

It's deployed on [Render](https://render.com) from [`render.yaml`](render.yaml) (a
Render "Blueprint"): connect the repo, Render builds `cmd/demo-server/Dockerfile` and
redeploys on every push to `main`.

## Running the demo stack

```bash
docker compose up -d --build
```

This starts three `mock-backend` replicas, the gateway, Prometheus, and Grafana
(anonymous viewer access, no login needed):

- Gateway: http://localhost:8080/api/orders
- Gateway metrics: http://localhost:9091/metrics
- Prometheus: http://localhost:9090
- Grafana dashboard: http://localhost:3000/d/api-gateway

Then walk through the gateway's behavior end-to-end:

```bash
./scripts/demo.sh
```

It demonstrates, against the running stack:
1. Round-robin distribution across all three backends
2. A backend going down, the health checker excluding it within a couple of probe
   intervals, then including it again once it recovers
3. Requests beyond the configured rate limit getting `429`s
4. A backend failing every request, its circuit breaker tripping to `open` (visible
   both in the responses and in `gateway_circuit_breaker_state`), and traffic
   continuing to flow through the other backends without interruption

## Running the tests

```bash
go test ./... -v
```

## Possible next steps

- Weighted / least-connections load balancing as alternatives to round-robin
- Request-level retries with backoff (currently a backend failure is returned to
  the client as-is; only proactive circuit-breaker skips are retried)
- TLS termination and mTLS to backends
- Config hot-reload instead of requiring a restart
