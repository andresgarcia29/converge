# Converge Production Deployment & Operations Guide

Converge deploys as a stateless control-plane `Deployment` (`converge-worker`) inside namespace `converge`, driving zero-credential Diverge `AgentTask` sandboxes inside namespace `factory-sandboxes`.

## 1. Prerequisites

- **Temporal cluster** reachable at `--temporal-address` (default `temporal-frontend.temporal.svc.cluster.local:7233`).
- **Diverge `v0.33.0+` controller & CRDs** (`divergedev.com/v1alpha1` `AgentTask`) installed on the Kubernetes cluster with external `pushMode: "none"` support.
- **Artifact store**: either local signed HTTP listener (`--storage-dir` + `--storage-public-url`) or an S3 / GCS XML-Interop bucket (`--s3-endpoint` + `--s3-bucket`).

## 2. Control-Plane Secret (`converge-control-plane-secrets`)

Create a `Secret` named `converge-control-plane-secrets` in namespace `converge` containing only the credentials required by your configured adapters:

| Variable | Purpose |
| --- | --- |
| `CONVERGE_GITLAB_TOKEN` / `CONVERGE_GITHUB_TOKEN` | VCS REST API token (also used to derive env-only `http.extraheader` Git HTTPS credentials unless overridden). |
| `CONVERGE_GIT_AUTH_HEADER` | Optional explicit HTTP `Authorization` header value for Git HTTPS clone/push operations. |
| `CONVERGE_WEBHOOK_SECRET` | HMAC-SHA256 shared secret for `/webhooks/converge` (e.g. `converge-cli judge` verdicts). |
| `CONVERGE_GITLAB_WEBHOOK_SECRET` / `CONVERGE_GITHUB_WEBHOOK_SECRET` | Signature/token secret for VCS provider webhooks. |
| `CONVERGE_STORAGE_SECRET` | HMAC signing secret when running with `SignedLocalStore` (`--storage-dir`). |
| `CONVERGE_S3_ACCESS_KEY_ID` / `CONVERGE_S3_SECRET_ACCESS_KEY` | S3 or GCS HMAC Interop credentials when running with `S3Store` (`--s3-endpoint`). |
| `CONVERGE_UPSTREAM_API_KEY` | Upstream LLM API key injected out-of-band by the opaque-nonce egress proxy (`--egress-addr`). |

## 3. Deploying Manifests

### Base Stack (In-Cluster Signed Local Storage)

```bash
kubectl apply -k deploy/kubernetes/
```

This creates namespaces `converge` and `factory-sandboxes`, least-privilege RBAC (`ServiceAccount` `converge-worker` + `Role` `converge-agenttask-manager` scoped to `factory-sandboxes`), `converge-policy` `ConfigMap`, `converge-worker` `Deployment` (with writable `/tmp` `emptyDir` under `readOnlyRootFilesystem: true`), `ClusterIP` `Service`, and sandbox `NetworkPolicy`.

### S3 / GCS XML-Interop Overlay (Recommended for Multi-Replica HA)

Update the bucket/endpoint/region flags in [patch-deployment-s3.yaml](../deploy/kubernetes/overlays/s3/patch-deployment-s3.yaml) and restrict `ipBlock.cidr` in [networkpolicy-s3-egress.yaml](../deploy/kubernetes/overlays/s3/networkpolicy-s3-egress.yaml), then apply:

```bash
kubectl apply -k deploy/kubernetes/overlays/s3/
```

## 4. Multi-Replica Webhooks & Independent Judge

- **VCS Webhooks:** Point GitLab pipeline/MR webhooks to `/webhooks/gitlab` and GitHub check-suite/review webhooks to `/webhooks/github` on `converge-worker`. Replicas share state via `TemporalWorkflowResolver`, falling back to Temporal Visibility + `QueryTaskState` on cold caches.
- **Independent Judge (Role 4):** Run out-of-band evaluation in CI or an isolated reviewer job and post an HMAC-signed verdict back to `/webhooks/converge`:

```bash
CONVERGE_WEBHOOK_SECRET=... converge-cli judge \
  --diff patch.diff \
  --head-sha "$HEAD_SHA" \
  --author converge-bot \
  --approver independent-judge \
  --webhook-url http://converge-worker.converge.svc.cluster.local:8080/webhooks/converge \
  --workflow-id "converge-task-${RUN_ID}"
```

## 5. Operations, Kill Switches, Janitor & Audit

- **Submit / inspect / abort tasks:**

```bash
converge-cli submit --input workorder.json --kind task
converge-cli status --workflow-id converge-task-123
converge-cli abort --workflow-id converge-task-123 --reason "operator halt"
```

- **Emergency kill switches (`flags.json`):** Set `"paused": true` to block new work and freeze transitions, or `"autoMergePaused": true` to keep verification running while escalating merges to humans.
- **Janitor cleanup:** `converge-worker` auto-bootstraps the `JanitorWorkflow` Temporal schedule when `--janitor-interval` is set (default `6h` in Kubernetes manifests), or you can trigger/update it manually via `converge-cli schedule-janitor`.
- **Observability & Compliance:** Scrape Prometheus metrics from `:9090/metrics` (`:9090/healthz` for probes) and verify tamper-evident hash-chained provenance logs offline via `converge-cli verify-audit /path/to/audit.ndjson`.
