# Changelog

All notable changes to **Converge** are documented in this file.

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
