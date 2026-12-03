# Reliable HTTP service

A small Go service for practicing crash recovery, graceful shutdown, and rolling updates. Docker Compose runs it locally. Kubernetes is only needed for the rollout demo.

Access to the planned hosted demo at `safeai-demo.merchantinfra.dev` is private. The hosting plan uses Terraform to manage Cloudflare DNS and Access. Contact the repository owner privately to request reviewer access. The steps below run the service on your own machine.

## Run locally

From the repository root, start the service with Docker Engine and Compose v2:

```sh
docker compose up --build --detach --wait
```

On Linux or WSL, `make up` runs the same startup and waits up to 40 seconds for the container health check. Once it is healthy, run the local greeting request.

```sh
curl -fsS http://127.0.0.1:8080/api/v1/hello
```

The first greeting on a fresh container returns `{"message":"Hello, world!","request_count":1,"version":"local"}`.

```sh
curl -i http://127.0.0.1:8080/healthz
curl -i http://127.0.0.1:8080/readyz
curl http://127.0.0.1:9090/metrics
```

The greeting includes the running version and a counter scoped to that process. Each successful greeting increases the counter. A restart resets it. Two replicas can return different counts. The rate limiter also keeps its state per replica. Clients sharing a NAT address share an allowance, and clients reaching multiple replicas can receive an allowance on each.

The default per-IP rate is **10 requests per second, burst 20**. Override with `RATE_LIMIT_RPS=5 RATE_LIMIT_BURST=10 make up`. A throttled request returns 429 with a whole-second `Retry-After`. The service uses the socket peer IP, so clients behind one proxy share its bucket. The limiter tracks up to 4,096 IPs, rejects new IPs at capacity, and periodically evicts buckets idle for five minutes. Liveness, readiness, and metrics are exempt.

The application accepts up to 128 concurrent greeting and landing-page requests. On SIGTERM or SIGINT it marks itself unready, waits three seconds for endpoint updates, then gives in-flight work eight seconds to finish. Compose and Kubernetes both allow 15 seconds before termination. The metrics listener exports `http_requests_total{route,method,status}` and excludes probes and scrapes.

## Reproduce the checks

The verification scripts use Bash, Make, coreutils, and curl. The Go tests require Go 1.25+ and a C compiler for the race detector. The optional rollout also requires kind and kubectl.

Start with [HTTP behavior and its tests](internal/service/http_test.go), then [the shutdown tests](cmd/service/shutdown_unix_test.go). One checks that a throttled greeting returns 429 and appears in the metrics. The other sends SIGTERM while a request is in flight and checks that the response finishes.

```sh
make test
make verify
make kind-up
make verify-rollout
```

Use `make down` to stop the local service and `make kind-down` to remove the demo cluster.

The [OCI deployment runbook](docs/oci.md) covers transfer, private Compose startup, and rollback. The [Cloudflare controls](docs/cloudflare.md) describe the proposed reviewer access policy.

See [Contributing](CONTRIBUTING.md) for the issue and review process, required CI check, and GitHub release workflow.

## Local verification

| Check | Observed result |
| --- | --- |
| Fresh clone of the pushed branch | One-command Compose startup passed. Readiness returned 200 and the first greeting returned count 1. |
| Go 1.26.11 on Linux amd64 | Race tests and vet passed, including held requests completing on SIGTERM and forced closure at the deadline. |
| Docker Engine 26.1.5 and Compose 2.26.1 in WSL | Healthy container. The greeting returned 200, a controlled burst returned 429 with Retry-After, and the private scrape counted both outcomes. |
| Isolated crash fixture | Docker restart count went from 0 to 1. The service recovered in 5 seconds and the first greeting returned count 1. |
| kind 0.33.0, Kubernetes 1.37.0, kubectl 1.37.3 | The v1 to v2 rollout served 23 requests through the ClusterIP in 6 seconds with zero failures. Fourteen hit v1 and nine hit v2. Both new replicas were Ready. |

## Alert and triage

Scrape the private metrics listener on each replica. The following PromQL expression alerts on an HTTP 5xx ratio above 1% with at least 100 requests in the last five minutes. Set the alert rule's `for` to `5m`. The traffic floor limits noise on a quiet service. Set the Prometheus scrape job name to `safeai` for these selectors.

```promql
(
  sum(rate(http_requests_total{job="safeai",status=~"5.."}[5m]))
  / sum(rate(http_requests_total{job="safeai"}[5m])) > 0.01
)
and (sum(increase(http_requests_total{job="safeai"}[5m])) >= 100)
```

1. Check readiness and liveness separately. A draining instance can be alive after it leaves the ready pool.
2. Inspect `docker compose ps` and `docker compose logs --tail=100`. Check the container restart count. On Kubernetes, check pod readiness, events, and the deployment rollout against the last known good version.
3. If the release introduced failures, restore the previous verified image and check the greeting, readiness, and error rate. On Kubernetes use `kubectl rollout undo` on the demo deployment and wait for rollout completion.

## What would change next

Make rate limits adjustable during traffic. The [hot-reload plan](docs/hot-reload.md) moves rate and burst into a mounted ConfigMap and defines one private reload endpoint for manual use or a config-reloader sidecar. Today the process reads these settings at startup. The follow-up test would change the limit under load and check each replica’s behavior, latency, and restart count.
