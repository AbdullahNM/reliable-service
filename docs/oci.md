# OCI Compose deployment

Run the local Compose and kind checks first. Use the approved A1 VM over the existing private SSH route with its verified host key. On the VM, use `uname -m`, `df -h "$HOME"`, `free -h`, `docker info`, and `docker compose version` to confirm Arm64, available capacity, and access to Docker Engine and Compose v2. Check ports `8080` and `9090` with `ss -ltn '( sport = :8080 or sport = :9090 )'`. Keep an existing demo on those ports when replacing it through the same Compose project.

## Transfer and deploy

From a Bash shell at the checked-out source root, set `OCI_SSH_TARGET` to your verified private SSH alias or target. Use a new release identifier for each transfer. The archive contains only files needed by the Compose build.

```bash
release=demo-001
staging=$(mktemp -d)
tar -czf "$staging/$release.tgz" .dockerignore Dockerfile compose.yaml go.mod cmd internal scripts/crash-once.sh
(cd "$staging" && sha256sum "$release.tgz" > "$release.tgz.sha256")
ssh "$OCI_SSH_TARGET" 'mkdir -p ~/safeai-demo/incoming ~/safeai-demo/releases'
scp "$staging/$release.tgz" "$staging/$release.tgz.sha256" "${OCI_SSH_TARGET}:safeai-demo/incoming/"
```

On the VM, verify the transfer and build the runtime natively. Use the same release identifier and keep the previous extracted release and image for rollback.

```bash
set -euo pipefail
release=demo-001
cd "$HOME/safeai-demo/incoming"
sha256sum -c "$release.tgz.sha256"
release_dir="$HOME/safeai-demo/releases/$release"
mkdir "$release_dir"
tar -xzf "$release.tgz" -C "$release_dir"
cd "$release_dir"
cat > compose.oci.yaml <<EOF
services:
  service:
    image: safeai-demo:$release
    build:
      args:
        VERSION: $release
EOF
export HOST_PORT=8080 METRICS_HOST_PORT=9090
compose=(docker compose -p safeai-demo -f compose.yaml -f compose.oci.yaml)
"${compose[@]}" config --quiet
"${compose[@]}" build service
"${compose[@]}" up --detach --no-build --pull never --wait --wait-timeout 40
"${compose[@]}" ps
```

## Verify on the VM

Run from the same shell. Expect both listeners on loopback, a successful greeting with the deployed version, and metrics on port `9090` only.

```bash
test "$("${compose[@]}" port service 8080)" = '127.0.0.1:8080'
test "$("${compose[@]}" port service 9090)" = '127.0.0.1:9090'
app=http://127.0.0.1:8080
for path in / /healthz /readyz; do
  curl --noproxy '*' -fsS --max-time 5 -o /dev/null "$app$path"
done
curl --noproxy '*' -fsS --max-time 5 "$app/api/v1/hello" |
  grep -E '"version"[[:space:]]*:[[:space:]]*"'"$release"'"'
test "$(curl --noproxy '*' -sS --max-time 5 -o /dev/null -w '%{http_code}' "$app/metrics")" = 404
curl --noproxy '*' -fsS --max-time 5 http://127.0.0.1:9090/metrics |
  grep 'http_requests_total.*route="/api/v1/hello".*status="200"'
```

From a separate client, verify that connecting directly to either origin port fails. Docker Engine releases before 28.0.0 can expose loopback-published ports to hosts on the same Layer 2 segment. On an older engine, verify that the OCI network rules and host firewall block inbound traffic to both ports, including Docker-forwarded traffic. Confirm both ports are unreachable from a peer on the same segment before use. [Docker port publishing](https://docs.docker.com/engine/network/port-publishing/#publishing-ports)

A host-installed connector on the A1 can route to `http://127.0.0.1:8080`. A connector on another VM needs its own approved private route to the application. Keep the app private until the owner approves a topology and confirms the reviewer hostname and identities.

With the approved [Cloudflare Access controls](cloudflare.md) active, verify an unauthenticated browser receives the Access sign-in flow, a non-allowlisted identity is denied, and an approved reviewer can use GET and HEAD on `/`, `/healthz`, `/readyz`, and `/api/v1/hello`. With a signed-in reviewer, check that `/metrics`, unexpected paths, and unsupported methods are rejected and that successful responses are uncached.

## Roll back

Use the retained last known good release with the same project and port settings. Run the smoke checks again with `release` set to the prior identifier. For a first deployment, run `docker compose -p safeai-demo -f compose.yaml -f compose.oci.yaml down` from its release directory to stop it.

```bash
release=demo-001
cd "$HOME/safeai-demo/releases/$release"
export HOST_PORT=8080 METRICS_HOST_PORT=9090
compose=(docker compose -p safeai-demo -f compose.yaml -f compose.oci.yaml)
"${compose[@]}" up --detach --no-build --pull never --wait --wait-timeout 40
```
