#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."

cluster=safeai-take-home
node_image=kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
curl_image=curlimages/curl:8.17.0@sha256:935d9100e9ba842cdb060de42472c7ca90cfe9a7c96e4dacb55e79e560b3ff40
probe_image=safeai-rollout-probe:curl-8.17.0
scratch=$(mktemp -d)
export KUBECONFIG="$scratch/kubeconfig"
export KIND_EXPERIMENTAL_PROVIDER=docker
traffic_log="$scratch/traffic.log"
run_id="$(date +%s)-$$"
probe=
traffic_pid=

kube() {
    kubectl --kubeconfig "$KUBECONFIG" --namespace "$cluster" --request-timeout=10s "$@"
}

cleanup() {
    local status=$?
    if [[ -n $traffic_pid ]]; then
        kill "$traffic_pid" 2>/dev/null || true
        wait "$traffic_pid" 2>/dev/null || true
    fi
    if [[ -n $probe ]]; then
        kube delete pod "$probe" --ignore-not-found --wait=false >&2 || true
    fi
    if (( status != 0 )) && [[ -f $traffic_log ]]; then
        cat "$traffic_log" >&2
    fi
    rm -f -- "$KUBECONFIG" "$traffic_log"
    rmdir -- "$scratch"
}
trap cleanup EXIT

fail() {
    printf '%s\n' "$*" >&2
    exit 1
}

load_service_image() {
    local version=$1 image="reliable-service:$1-$run_id"
    timeout 10m docker build --build-arg "VERSION=$version" --tag "$image" . >&2 || return
    timeout 120s kind load docker-image --name "$cluster" "$image" >&2 || return
    echo "$image"
}

await_rollout() {
    kube rollout status deployment/reliable-service --timeout=100s --request-timeout=0
}

apply_baseline() {
    local image
    image=$(load_service_image v1)
    sed "s,image: reliable-service:v1,image: $image," deploy/kind/service.yaml | kube apply -f -
    await_rollout
}

start_probe() {
    if ! timeout 10s docker image inspect "$curl_image" >/dev/null 2>&1; then
        timeout 5m docker pull "$curl_image"
    fi
    timeout 10s docker image tag "$curl_image" "$probe_image"
    timeout 120s kind load docker-image --name "$cluster" "$probe_image"

    probe="rollout-probe-$run_id"
    kube create -f - <<EOF
apiVersion: v1
kind: Pod
metadata:
  name: $probe
spec:
  automountServiceAccountToken: false
  restartPolicy: Never
  activeDeadlineSeconds: 240
  containers:
    - name: probe
      image: $probe_image
      imagePullPolicy: Never
      command: ["sleep", "240"]
EOF
    kube wait "pod/$probe" --for=condition=Ready --timeout=60s --request-timeout=0
    timeout 165s kubectl --kubeconfig "$KUBECONFIG" --namespace "$cluster" exec -i "$probe" -- sh -s \
        < scripts/rollout-traffic.sh > "$traffic_log" 2>&1 &
    traffic_pid=$!

    local deadline=$((SECONDS + 20))
    until grep -Fq 'Observed version v1' "$traffic_log"; do
        kill -0 "$traffic_pid" 2>/dev/null || fail 'Traffic runner exited before seeing v1'
        (( SECONDS < deadline )) || fail 'Traffic runner did not see v1 within 20s'
        sleep 0.2
    done
}

case ${1:-} in
    up)
        clusters=$(timeout 10s kind get clusters)
        if ! grep -Fxq "$cluster" <<< "$clusters"; then
            timeout 5m kind create cluster --name "$cluster" --image "$node_image" --wait 120s
        fi
        timeout 10s kind get kubeconfig --name "$cluster" > "$KUBECONFIG"
        kube create namespace "$cluster" --dry-run=client -o yaml | kube apply -f -
        apply_baseline
        ;;
    down)
        timeout 90s kind delete cluster --name "$cluster"
        ;;
    verify)
        timeout 10s kind get kubeconfig --name "$cluster" > "$KUBECONFIG" ||
            fail 'Start the dedicated kind cluster with make kind-up'
        # Reset to a fresh v1 image before sampling, including on repeated runs.
        apply_baseline
        updated_image=$(load_service_image v2)
        start_probe
        if kube set image deployment/reliable-service "service=$updated_image" && await_rollout; then
            rollout_status=0
        else
            rollout_status=$?
        fi
        kube exec "$probe" -- touch /tmp/rollout-complete
        if wait "$traffic_pid"; then
            traffic_status=0
        else
            traffic_status=$?
        fi
        traffic_pid=
        if (( rollout_status != 0 || traffic_status != 0 )); then
            fail "Rollout status=$rollout_status, traffic status=$traffic_status"
        fi
        cat "$traffic_log"
        ;;
    *)
        fail 'Usage: bash scripts/kind.sh {up|down|verify}'
        ;;
esac
