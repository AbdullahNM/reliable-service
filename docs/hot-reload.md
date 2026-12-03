# Rate-limit hot reload

This is a future implementation plan. The service currently reads rate and burst from the environment at startup.

## Configuration and reload

- Store both settings in one file, `limiter.json`, in a mutable ConfigMap. Mount its directory read-only at `/etc/reliable-service/limits` in the application and optional sidecar. A directory mount follows kubelet's projected updates. Environment variables require a restart, and a `subPath` mount stays on the original file. Edit the existing ConfigMap without changing the Pod template. [Kubernetes ConfigMap updates](https://kubernetes.io/docs/tutorials/configuration/updating-configuration-via-a-configmap/)
- In file mode, require a valid file at startup. On each reload, reopen the file, read it with a size limit, and validate both fields before applying either. Reuse the current bounds for rate (finite, from 0.01 to 1,000,000 requests per second) and burst (positive 32-bit integer). Reject missing or unknown fields and malformed content. Serialize reloads from file read through commit. Keep the last valid settings on errors and record the applied file digest and reload outcome in per-Pod logs. Reapplying the same valid settings records the observed digest without changing bucket state.
- Add `POST /-/reload` on a dedicated listener bound to `127.0.0.1:9091` inside the Pod. The handler accepts an empty body and reads the mounted file. Return HTTP 200 for success or a no-op, 422 for invalid data, and 503 for a transient read failure. Keep the listener off the public Service, ingress and metrics listener. Treat containers in the Pod as trusted peers. Restrict ConfigMap edits and Pod port-forward access to authorized operators through namespace RBAC. [Pod networking](https://kubernetes.io/docs/concepts/workloads/pods/#pod-networking) · [Port-forward permissions](https://kubernetes.io/docs/tasks/access-application-cluster/port-forward-access-application-cluster/)
- For a manual reload, port-forward each named Pod on loopback, then send an empty POST after kubelet projects the update. Confirm the desired digest in each Pod's logs. A successful POST can still have read the previous ConfigMap generation if projection is pending.

## Optional automatic trigger

Use the Prometheus Operator `prometheus-config-reloader` as a standalone sidecar in each Pod. Pin the tested image by digest and start with the following arguments.

```text
--watched-dir=/etc/reliable-service/limits
--watch-interval=15s
--delay-interval=1s
--retry-interval=3s
--reload-timeout=3s
--reload-method=http
--reload-url=http://127.0.0.1:9091/-/reload
```

Version 0.95.2 uses a directory watch plus periodic checks and sends an empty POST. It requires HTTP 200, so a 204 response would trigger retries. HTTP mode needs no Prometheus runtime-info endpoint. The sidecar reads the mounted volume and needs no Kubernetes API permissions. Each replica picks up the projection independently, so different Pods can briefly enforce different limits. [Reloader flags](https://github.com/prometheus-operator/prometheus-operator/blob/v0.95.2/cmd/prometheus-config-reloader/main.go#L57-L98) · [HTTP trigger source](https://github.com/thanos-io/thanos/blob/v0.42.5/pkg/reloader/reloader.go#L632-L648)

## State and verification

Commit rate and burst together under the existing limiter mutex. At the change time, bring each existing bucket current using the old rate and cap its tokens to the new burst. Future refill uses the new rate. Increasing the burst gives existing clients more room to refill. New clients start with the new burst. Track refill time separately from last request time so reloads do not postpone idle eviction. Preserve the request counter, metrics and client map.

Run race tests for concurrent reloads and requests, invalid updates, duplicate reloads, and both increasing and decreasing limits. In kind, record both Pod UIDs and container restart counts. For each trigger mode, patch only the ConfigMap, wait for both replicas to report the expected digest, and test changed burst and refill behavior directly against each Pod. Confirm readiness and the public route stay available, invalid updates leave the last valid limits in place, and the admin endpoint is inaccessible through the public Service. Restore the previous file through the same edit and reload path, then confirm its behavior and compare the original UIDs and restart counts.
