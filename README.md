# Converge — Proof-Carrying Software Factory Control Plane

Converge is the architectural counterpart to **Diverge**: where Diverge branches work outward into isolated sandboxes and preview environments, **Converge** verifies changes independently and safely fences them back into `main`.

## Core Principles

1. **Five-Role Separation of Duties:**
   - **Builder / Codemod Sandbox** — runs inside an isolated zero-credential sandbox (`PushMode: none`) and emits only a unified `patch.diff` + metadata.
   - **Out-of-Band Guard & Signer** — inspects diffs outside the untrusted container (`CheckProtectedPaths`, `CheckDiffContent`), binds exact commit SHAs, and opens a silent draft pull/merge request.
   - **Authoritative Verifier** — runs clean-checkout CI pipelines (immutable-test check, strict suppression checks, SAST/dependency scans).
   - **Independent Judge** — evaluates diffs independently once CI passes against a calibrated confidence threshold, with truncation clamping on oversized diffs.
   - **Publisher & Automerger** — separates change-publishing identity from unattended merge identity, enforcing live VCS API atomic `sha`, `ci_source_sha`, and `main`-drift verification.
2. **Formally Verified Control Plane (`specs/tla/FactoryControlPlane.tla`):**
   - Exhaustively model-checked with TLC across 7 safety invariants (atomic SHA fence, `LeaseExpires` zombie-merge prevention, `NoDuplicateBaseMerge`, merged-results `ciSourceSHA`, non-self-approval, protected-path & truncation clamps, DAG ordering) and weak-fairness liveness (`EventuallyTerminates`).
3. **Zero-Credential Sandboxes:**
   - Sandboxes hold zero VCS tokens, cloud IAM keys, or direct LLM credentials; egress routes strictly via signed URLs and an opaque-nonce egress forwarder.

## Quick Verification

```bash
make check   # go vet, go test -race, and TLC model checks across all configs
```
