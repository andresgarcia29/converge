# Changelog

All notable changes to **Converge** are documented in this file.

## v0.2.0 (2026-12-11)

Production runtime, Diverge v0.33.0 AgentTask integration, SigV4 S3/GCS storage, Role 4 independent judge, and multi-replica HA support.

- **Diverge `AgentTask` Executor & Orphan CR Sweeper (`pkg/sandbox`)** — Added `DivergeAgentTaskExecutor` submitting `divergedev.com/v1alpha1` `AgentTask` CRs in zero-credential `pushMode: "none"` / `ephemeralWorkspace: true` isolation with timeout/orphan reaping (`SweepOrphanAgentTasks`).
- **Temporal `JanitorWorkflow` Schedules (`pkg/client`, `cmd/converge-cli`)** — Added `EnsureJanitorSchedule` and `converge-cli schedule-janitor` for recurring cleanup.
- **SigV4 S3 / GCS XML-Interop Artifact Store (`pkg/storage`)** — Added pure-stdlib `S3Store` supporting AWS SigV4 presigned URLs, lazy tarball staging (`HEAD -> 404 -> PUT -> GET`), and bounded `FetchPatch`.
- **GitHub Poller & Digest Parity (`pkg/vcs`)** — Added `PollChangeStatus`, `CloseChange`, `CountOpenHumanReviews`, and `PublishWaveDigest` implementations on `GitHubProvider` and wired them into `converge-worker`.
- **Worker Public URL Flags & Production Kustomize (`cmd/converge-worker`, `deploy/kubernetes/`, `docs/`)** — Added `--storage-public-url` / `--egress-public-url`, safe in-cluster Kubernetes SA token/CA detection, `namespace.yaml`, `rbac.yaml`, `kustomization.yaml`, `overlays/s3/`, and `docs/deployment.md`.
- **End-to-End Verification (`pkg/integration`)** — Added `TestIntegration_DivergeAgentTaskAndS3StoreE2E` covering `DivergeAgentTaskExecutor` + `S3Store` + `RepoTaskWorkflow` through trace & audit verification.
- **Independent Judge (`pkg/judge`, `cmd/converge-cli`)** — Added `RuleBasedEvaluator`, fail-closed `HTTPModelEvaluator`, HMAC-signed `/webhooks/converge` verdict delivery (`PostVerdict`), `converge-cli judge`, and CI `golangci-lint` enforcement.
- **Production Runtime & Release Hardening** — Added env-only Git HTTPS auth (`http.extraheader`), `git` + `ca-certificates` in the non-root runtime image, `/tmp` `emptyDir` mount for read-only-rootfs Kubernetes pods, Docker Compose public URL defaults, and multi-arch `.github/workflows/release.yml`.
- **Multi-Replica Webhook Routing & S3 Janitor** — Added `TemporalWorkflowResolver` (warm local cache with Temporal Visibility + `QueryTaskState` fallback), `S3Store.SweepExpiredObjects` via SigV4 ListObjectsV2, and `--janitor-interval` auto-bootstrap in `converge-worker`.

## v0.1.0 (2026-12-11)

Initial Apache-2.0 release of Converge — a proof-carrying software factory control plane.

### Control Plane & Formal Verification
- **TLA+ Specification (`specs/tla/FactoryControlPlane.tla`)** — Model-checked across three TLC configurations (`FactoryControlPlane_retry.cfg`, `FactoryControlPlane_multi_safety.cfg`, `FactoryControlPlane_train_liveness.cfg`) verifying 7 safety invariants (atomic SHA fence, zombie-merge lease expiration, `NoDuplicateBaseMerge`, `ciSourceSHA` provenance, non-self-approval, protected-path & truncation clamps, DAG ordering) and weak-fairness termination.
- **Temporal Workflows (`pkg/workflows`)** — Deterministic `RepoWriteLeaseWorkflow` (priority queue with monotonic fencing epochs and Continue-As-New), `RepoTaskWorkflow`, `FleetRolloutWorkflow` (canary wave progression with failure circuit-breaker and consolidated digest), `FactoryRunWorkflow` (topological cross-repo DAG), and fault-isolated `JanitorWorkflow`.
- **Typed Client SDK & Worker Registration (`pkg/client`, `pkg/worker`)** — Strongly typed workflow launcher, query, and abort client plus `worker.Register` helper.

### Five-Role Separation of Duties & Runtime Adapters
- **Zero-Credential Sandboxes (`pkg/sandbox`)** — `CommandSandboxExecutor` (`ScrubbedEnv`, traversal- and symlink-safe `ExtractTarGzSafe`, baseline git diff capture) and `RemoteSandboxExecutor` (`pushMode: "none"`).
- **HMAC-Signed Object Store & Git Archive Stager (`pkg/storage`)** — `SignedLocalStore` binding `GET`/`PUT` URLs to HTTP method, normalized path, and expiry via HMAC-SHA256, plus `GitArchiveTarballStager`.
- **Opaque-Nonce LLM Egress Proxy (`pkg/egress`)** — `NonceBudgetStore` (`crypto/rand` 256-bit nonces mapped to fail-closed USD cent ceilings) and `Proxy` enforcing path allowlists and upstream credential swapping.
- **Out-of-Band Patch Guard (`pkg/inspector`)** — `PatchInspector` and isolated `LocalGitBranchPusher` validating changed paths and blocking added suppression comments before branch creation.
- **Fail-Closed Policy & Control Flags (`pkg/policy`)** — JSON `Store` (`highAssurancePatterns` overrides, unknown-repo deny defaults) and `FileControlFlagsProvider`.
- **Tamper-Evident Audit & Trace Validation (`pkg/audit`, `pkg/converge`)** — Hash-chained zero-snippet `NDJSONArchiver`, `audit.VerifyChain`, and `ValidateControlPlaneTrace`.
- **VCS, Webhooks, Drivers & Telemetry (`pkg/vcs`, `pkg/webhook`, `pkg/driver`, `pkg/metrics`)** — GitLab REST v4 & GitHub REST v3 `VCSProvider` adapters behind `RateLimitedVCSProvider`, signature-verified webhook router + `MemoryWorkflowResolver`, builder CLI drivers with stream-json cache telemetry parsing, and Prometheus `/metrics`.

### Tooling, Packaging & Integration Verification
- **Schemas & Codegen (`proto/`, `gen/`)** — Protobuf contracts validated with `buf lint` and offline `protoc-gen-go` bindings with domain round-trip converters.
- **Binaries, Containers & Manifests (`cmd/`, `Dockerfile`, `deploy/`)** — `converge-cli` (with `validate-trace`, `check-guard`, `check-dag`, `verify-audit`, `submit`, `status`, `abort`, `version`), `converge-worker`, non-root distroless `Dockerfile`, hardened Kubernetes manifests with sandbox `NetworkPolicy`, local Docker Compose stack, runnable examples (`examples/`), and `SECURITY.md`.
- **Five-Role Integration Suite (`pkg/integration`)** — Positive and negative E2E tests covering full auto-merge, suppression-comment rejection before push, protected-path human escalation, and webhook-driven convergence.
