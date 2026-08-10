# Why a gateway needs both a health checker and a circuit breaker

`api-gateway` has two mechanisms that both, on the surface, do the same thing: stop
sending traffic to a backend that's in trouble. The [`internal/healthcheck`](../internal/healthcheck)
package probes `/healthz` on a timer. The [`internal/circuitbreaker`](../internal/circuitbreaker)
package trips per backend after consecutive request failures. It would be reasonable to
ask why the gateway needs both instead of picking one and calling it done. This is the
reasoning behind keeping them separate — and where each one alone falls short.

## They answer different questions

The health checker asks: **"can I reach this backend's `/healthz` endpoint right now?"**
It's out-of-band — it runs on its own timer, independent of real traffic, and probes
every backend in a route's pool whether or not anyone is actually calling that route.

The circuit breaker asks: **"have recent *real requests* to this backend been
failing?"** It's in-band — it only knows what actual traffic tells it, and it reacts to
that immediately, without waiting for the next probe interval.

Those are genuinely different signals, and each one has a failure mode the other one
catches.

### Case 1: the backend is up, but broken

The demo backend's `failing` mode is deliberately modeled on a real incident shape:
`/healthz` keeps returning `200` — the process is alive, it can accept a TCP connection,
it can answer a trivial request — but every request to the actual route 500s (a DB
connection pool exhausted on a specific query path is a common real-world version of
this). A health-check-only gateway would never notice. It's still asking "can I reach
`/healthz`?" and getting "yes" every three seconds. Meanwhile every real customer
request keeps landing on a backend that's failing 100% of the time.

The circuit breaker catches this because it doesn't care whether the backend is
*reachable* — it counts what's actually happening to real requests, and trips after
`failure_threshold` consecutive failures regardless of what `/healthz` says.

### Case 2: the backend is unreachable, but traffic is quiet

Now invert it: the backend's process has crashed, or there's a network partition, and
the route it serves gets one request every few minutes. A circuit-breaker-only gateway
only learns anything when a request actually gets routed there — on a quiet route, that
could be a long wait, and every request that lands there in the meantime is a real
failure a real caller sees.

The health checker catches this deterministically, on its own schedule, independent of
how much real traffic is flowing. It doesn't need customer requests to notice something
is wrong.

Together: the health checker is the low-traffic / total-outage detector, the circuit
breaker is the "technically up but broken" detector. Neither one subsumes the other.

## Why half-open needs a concurrency limit, not just "try one"

The obvious version of half-open is: after the cooldown, let exactly one request
through as a trial. `api-gateway`'s breaker instead allows up to
`half_open_max_requests` *concurrent* trial requests
([`circuitbreaker.go`](../internal/circuitbreaker/circuitbreaker.go), `Allow`).

The reason is concurrency, not request count. If a route is getting meaningful traffic
when the cooldown expires, "one request" doesn't mean one request — a dozen requests
can arrive in the same instant, all see `HalfOpen`, and without a cap all dozen would
be let through simultaneously. That's a thundering herd hitting a backend that just
came back up, which can be enough on its own to trip it right back into `Open` — not
because it's actually still broken, but because it got hit with a burst the moment it
was given a chance to prove otherwise. Capping concurrent trial requests turns "let it
prove itself" into an actual controlled test instead of a stampede.

## Why "consecutive failures," and where that falls short

The breaker counts *consecutive* failures, not a rolling error rate. That's a
deliberate simplicity tradeoff: consecutive-failure counting is a single integer with
no data structure and no window to size or expire. The real cost is that it can't tell
"one failure in every ten requests, indefinitely" from "totally fine" — a backend that
is 10% broken forever never trips, because every failure gets reset by the next
success. A percentage/rolling-window threshold (closer to what Hystrix or Envoy's
outlier detection do) would catch that case, at the cost of a windowed counter per
backend instead of one integer. That's a reasonable next step if this needed to handle
a backend that's flaky rather than binary up/down — noted as a possible improvement in
the [README](../README.md#possible-next-steps).

## Why per-backend, not per-route

Every breaker in the codebase is scoped to one backend, not one route
([`gateway.go`](../internal/gateway/gateway.go), `newRouteHandler`). A route with three
backends and one bad replica should keep routing to the other two at full health — a
route-level breaker would trip the whole route over one broken instance, taking down
capacity that was never actually a problem.

## Independent configuration on purpose

`health_check` and `circuit_breaker` have entirely separate thresholds and timers in
[`config.go`](../internal/config/config.go), and that's intentional, not an oversight.
They should usually have different sensitivities: a health check that flips too
eagerly pulls a backend fully out of rotation on a transient blip, so it's usually
tuned conservative (`unhealthy_threshold: 2`, meaning two consecutive failed probes).
The circuit breaker is already reacting to failures real callers are experiencing right
now, so it can afford to be faster. Coupling their thresholds together would force one
mechanism's tuning to compromise for the other's.
