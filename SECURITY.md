# Security Architecture & Vulnerability Disclosure

## Threat Model & Isolation Boundaries

Converge enforces strict separation of duties between untrusted execution sandboxes and privileged control-plane components:

1. **Zero-Credential Sandboxes (`pkg/sandbox`, `deploy/kubernetes/base/rbac.yaml`, `deploy/kubernetes/base/networkpolicy.yaml`)**:
   - Builder/codemod environments run via scrubbed child process variables (`ScrubbedEnv`) or isolated Diverge `v0.33.0+` `AgentTask` CRs (`orchestrationMode: "external"`, `pushMode: "none"`, `ephemeralWorkspace: true`), and never receive VCS tokens, cloud IAM keys, Temporal credentials, or upstream LLM API keys.
   - `converge-worker` holds only a least-privilege namespace-scoped `Role` (`deploy/kubernetes/base/rbac.yaml`) granting `get`, `list`, `create`, and `delete` on `divergedev.com/agenttasks` inside `factory-sandboxes`.
   - Egress from sandbox pods is restricted by `NetworkPolicy` to DNS (`53`) and Converge's signed artifact store (`8090`) + opaque-nonce LLM egress proxy (`8091`) (or presigned HTTPS object store endpoints in `deploy/kubernetes/overlays/s3/`).
   - Source tarballs and patches move exclusively via short-lived, method- and path-bound URLs (`SignedLocalStore` HMAC or `S3Store` AWS SigV4 presigned URLs) enforcing strict size limits and traversal prevention (`ExtractTarGzSafe`), while Git HTTPS operations on the worker use env-only `http.extraheader` injection (`GIT_CONFIG_COUNT`/`KEY_0`/`VALUE_0`) with zero credentials in URLs or argv.
   - Outbound LLM traffic authenticates via per-run 256-bit `crypto/rand` opaque nonces bound to fail-closed spend ceilings (`pkg/egress/proxy.go`), swapped out-of-band for provider credentials and revoked upon task completion or abort.

2. **Out-of-Band Patch Guard & Anti-Tamper Fence (`pkg/inspector`, `pkg/converge/guard.go`)**:
   - Sandboxes cannot push branches directly (`pushMode: "none"`). They emit only a unified patch (`patch.diff`) and telemetry JSON.
   - Outside the sandbox, `PatchInspector` validates patch size, checks for deleted/modified/renamed protected files (`.gitlab-ci.yml`, `.github/workflows/`, `CODEOWNERS`, plus configured patterns), and blocks added linter/coverage/type-checker suppressions before any commit or push occurs.

3. **Independent Judge & Formally Verified Auto-Merge Fences (`pkg/judge`, `specs/tla/FactoryControlPlane.tla`, `pkg/converge/guard.go`)**:
   - Role 4 independent evaluation (`pkg/judge`) always executes deterministic pre-filters first (enforcing non-self-approval, non-empty diff, truncation clamping, protected-path rejection, and diff-content rule rejection across the full untruncated patch) before querying any LLM endpoint, and emits HMAC-signed (`X-Converge-Signature-256`) `/webhooks/converge` verdicts.
   - Unattended merges require Tier-0 policy opt-in, calibrated confidence thresholds, verified `HEAD` == `ciSourceSHA` == `approvedSHA` matching, live default-branch non-drift (`LiveMainHeadSHA == MainBaseSHA`), non-self-approval (`ApproverActor != AuthorActor`), zero protected path touches, and an active monotonic fencing lease epoch (`RepoWriteLeaseWorkflow`).
   - Repositories matching `highAssurancePatterns` and unknown repositories fail closed (`AllowAutoMerge=false`, `AllowLLMAutoMerge=false`).

4. **Tamper-Evident Zero-Snippet Provenance (`pkg/audit`)**:
   - Audit records exclude raw code/diff snippets and are appended as hash-chained NDJSON entries (`verify-audit`).

## Reporting a Vulnerability

Please report suspected security vulnerabilities privately to the repository maintainers via GitHub Security Advisories (or direct encrypted contact) rather than opening public issues with exploit details. Include reproduction steps, affected component paths, and impact assessment.
