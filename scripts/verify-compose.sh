#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."

# Keep verification separate from a running demo and avoid reserving a port.
export HOST_PORT=0
export METRICS_HOST_PORT=0
# One root request and one greeting consume this burst. Refill takes 100s.
export RATE_LIMIT_RPS=0.01
export RATE_LIMIT_BURST=2
project="safeai-verify-$$-$RANDOM"
compose=(docker compose --project-name "$project" -f compose.yaml)
stack=("${compose[@]}")

cleanup() {
    local status=$?
    if (( status != 0 )); then
        timeout 10s "${stack[@]}" ps --all >&2 || true
        timeout 10s "${stack[@]}" logs --tail=40 >&2 || true
    fi
    timeout 30s "${stack[@]}" down >&2 || exit 1
    exit "$status"
}
trap cleanup EXIT

fail() {
    printf '%s\n' "$*" >&2
    exit 1
}

http() {
    curl --noproxy '*' --silent --show-error --max-time 2 "$@"
}

http_status() {
    http --output /dev/null --write-out '%{http_code}' "$url$1"
}

loopback_url() {
    local address
    address=$(timeout 10s "${stack[@]}" port service "$1")
    [[ $address == 127.0.0.1:* ]] || fail "Expected a loopback port, got $address"
    printf 'http://%s\n' "$address"
}

start() {
    timeout 10m "${stack[@]}" up --build --detach --wait --wait-timeout 40
    id=$(timeout 10s "${stack[@]}" ps --quiet service)
    url=$(loopback_url 8080)
    metrics_url=$(loopback_url 9090)
}

greeting() {
    local response
    response=$(http --fail "$url/api/v1/hello")
    local count_pattern='"request_count"[[:space:]]*:[[:space:]]*'"$1"'[[:space:]]*[,}]'
    local version_pattern='"version"[[:space:]]*:[[:space:]]*"local"'
    [[ $response =~ $count_pattern && $response =~ $version_pattern ]] ||
        fail "Expected request_count=$1 and version=local, got: $response"
}

start
[[ $(http_status /) == 200 ]] || fail "Root endpoint is unavailable"
[[ $(http_status /healthz) == 200 ]] || fail "Liveness endpoint is unavailable"
[[ $(http_status /readyz) == 200 ]] || fail "Readiness endpoint is unavailable"
[[ $(http_status /metrics) == 404 ]] || fail "Metrics are accessible on the public listener"
baseline=$(http --fail "$metrics_url/metrics")
if grep -Fq 'http_requests_total{route="/api/v1/hello",' <<< "$baseline"; then
    fail "Greeting metrics appeared before the first greeting"
fi
greeting 1
throttled=$(http --output /dev/null --dump-header - --write-out '%{http_code}' "$url/api/v1/hello")
[[ $(tail -n 1 <<< "$throttled") == 429 ]] || fail "Expected the next greeting to return HTTP 429"
grep -Eiq '^Retry-After:[[:space:]]+[1-9][0-9]*[[:space:]]*$' <<< "$throttled" ||
    fail "Throttled response did not include Retry-After"
metrics=$(http --fail "$metrics_url/metrics")
grep -Fxq 'http_requests_total{route="/api/v1/hello",method="GET",status="200"} 1' <<< "$metrics" ||
    fail "Metrics did not count the successful greeting exactly once"
grep -Fxq 'http_requests_total{route="/api/v1/hello",method="GET",status="429"} 1' <<< "$metrics" ||
    fail "Metrics did not count the throttled greeting exactly once"
[[ $(http --fail "$metrics_url/metrics") == "$metrics" ]] ||
    fail "Scraping the metrics changed the request counters"
echo 'Production image smoke passed. Public endpoints, HTTP 429 with Retry-After, and private counters verified.'
timeout 30s "${stack[@]}" down

stack=("${compose[@]}" -f scripts/crash-fixture.compose.yaml)
start
greeting 1
greeting 2
# Docker considers the container successfully started after ten seconds of uptime.
sleep 10
before=$(timeout 10s docker inspect --format '{{.RestartCount}}' "$id")
[[ $before == 0 ]] || fail "Fixture restarted before fault injection"
timeout 10s "${stack[@]}" exec -T service touch /tmp/crash-now

started=$SECONDS
deadline=$((SECONDS + 35))
while (( SECONDS < deadline )); do
    state=$(timeout 5s docker inspect --format '{{.RestartCount}} {{if .State.Health}}{{.State.Health.Status}}{{end}}' "$id")
    read -r restart_count health <<< "$state"
    if (( restart_count > before )); then
        (( restart_count == before + 1 )) || fail "Expected exactly one Docker restart, got $restart_count"
        if [[ $health == healthy ]]; then
            # Docker may allocate a different ephemeral host port on restart.
            url=$(loopback_url 8080)
            greeting 1
            timeout 10s "${stack[@]}" exec -T service test -f /tmp/crash-once
            printf 'Crash recovery passed. Docker restart count %d -> %d, recovery %ds, first greeting count 1.\n' \
                "$before" "$restart_count" "$((SECONDS - started))"
            exit 0
        fi
    fi
    sleep 0.25
done
fail "No healthy restarted container within 35s (last state: ${state:-unknown})"
