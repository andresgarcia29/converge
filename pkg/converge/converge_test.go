package converge

import (
	"context"
	"regexp"
	"slices"
	"testing"
)

func validAutoMergeInput() AutoMergeInput {
	return AutoMergeInput{
		EffectiveTier: AutonomyTier0Automated,
		Policy: RepoPolicy{
			RepoPath:       "team-a/payments-api",
			AllowAutoMerge: true,
			MinConfidence:  5,
		},
		Order: WorkOrder{
			RunID:          "run-1",
			Tier:           AutonomyTier0Automated,
			AllowAutoMerge: true,
		},
		Proof: ProofBundle{
			RepoPath:    "team-a/payments-api",
			BaseSHA:     "aaa111",
			MainBaseSHA: "main1",
			HeadSHA:     "head2",
			CISourceSHA: "head2",
			CodemodOnly: true,
			Results: []CriterionProof{
				{CriterionID: "c1", ProofKind: "ci", Status: ProofProven},
			},
		},
		Review: ReviewDecision{
			Verdict:         VerdictApproved,
			ApprovedSHA:     "head2",
			AuthorActor:     "converge-bot",
			ApproverActor:   "reviewer-bot",
			MergeConfidence: 5,
		},
		LiveChange: MergeState{
			ChangeHeadSHA:   "head2",
			CISourceSHA:     "head2",
			LiveMainHeadSHA: "main1",
		},
	}
}

func TestEvaluateAutoMerge(t *testing.T) {
	t.Run("allows clean codemod tier0", func(t *testing.T) {
		got := EvaluateAutoMerge(validAutoMergeInput())
		if !got.Allowed {
			t.Fatalf("expected allowed, got %+v", got)
		}
	})

	cases := []struct {
		name   string
		mutate func(*AutoMergeInput)
		reason string
	}{
		{
			name:   "blocks non-tier0",
			mutate: func(in *AutoMergeInput) { in.EffectiveTier = AutonomyTier1Scoped },
			reason: "effective_tier_not_tier0",
		},
		{
			name:   "blocks high-assurance exclusion",
			mutate: func(in *AutoMergeInput) { in.Policy.HighAssuranceExcluded = true },
			reason: "high_assurance_excluded",
		},
		{
			name:   "fails closed when min confidence unconfigured",
			mutate: func(in *AutoMergeInput) { in.Policy.MinConfidence = 0 },
			reason: "min_confidence_unconfigured",
		},
		{
			name:   "blocks llm edits unless opted in",
			mutate: func(in *AutoMergeInput) { in.Proof.CodemodOnly = false },
			reason: "llm_edits_require_human_review",
		},
		{
			name:   "blocks protected paths",
			mutate: func(in *AutoMergeInput) { in.Proof.TouchedProtectedPaths = true },
			reason: "touched_protected_paths",
		},
		{
			name:   "blocks self approval",
			mutate: func(in *AutoMergeInput) { in.Review.ApproverActor = in.Review.AuthorActor },
			reason: "self_approval_forbidden",
		},
		{
			name:   "blocks truncated diff",
			mutate: func(in *AutoMergeInput) { in.Review.TruncatedDiff = true },
			reason: "review_diff_truncated",
		},
		{
			name:   "blocks low confidence",
			mutate: func(in *AutoMergeInput) { in.Review.MergeConfidence = 3 },
			reason: "confidence_below_threshold:3<5",
		},
		{
			name:   "blocks ci source sha mismatch",
			mutate: func(in *AutoMergeInput) { in.LiveChange.CISourceSHA = "stale-sha" },
			reason: "sha_mismatch_across_change_ci_or_review",
		},
		{
			name:   "blocks main branch drift",
			mutate: func(in *AutoMergeInput) { in.LiveChange.LiveMainHeadSHA = "main2" },
			reason: "main_branch_drifted",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := validAutoMergeInput()
			tc.mutate(&in)
			got := EvaluateAutoMerge(in)
			if got.Allowed || got.Reason != tc.reason {
				t.Fatalf("got %+v, want Allowed=false Reason=%q", got, tc.reason)
			}
		})
	}
}

func TestCheckProtectedPaths(t *testing.T) {
	files := []string{
		"internal/service/handler.go",
		".gitlab-ci.yml",
		"CODEOWNERS",
		".github/workflows/release.yml",
		"lefthook.yml",
		".trivyignore.yaml",
		".golangci.yml",
		"tsconfig.json",
		"eslint.config.js",
		"vitest.config.ts",
		"playwright.config.ts",
		"buf.yaml",
		".platform/suppression-ack",
		"policy/rules.rego",
		"specs/tla/safety.tla",
		"notes.md",
	}
	extra := []string{"policy/", "*.tla"}
	hits := CheckProtectedPaths(files, extra)
	want := []string{
		".gitlab-ci.yml",
		"CODEOWNERS",
		".github/workflows/release.yml",
		"lefthook.yml",
		".trivyignore.yaml",
		".golangci.yml",
		"tsconfig.json",
		"eslint.config.js",
		"vitest.config.ts",
		"playwright.config.ts",
		"buf.yaml",
		".platform/suppression-ack",
		"policy/rules.rego",
		"specs/tla/safety.tla",
	}
	if len(hits) != len(want) {
		t.Fatalf("got %v, want %v", hits, want)
	}
	for i := range want {
		if hits[i] != want[i] {
			t.Fatalf("hit[%d] = %q, want %q", i, hits[i], want[i])
		}
	}
}

func TestCheckDiffContent(t *testing.T) {
	rules := []DiffContentRule{
		{
			Name:             "no-go-mod-replace",
			FileGlob:         "go.mod",
			AddedLinePrefix:  "replace ",
			AddedLinePattern: regexp.MustCompile(`^replace\s*\(`),
		},
	}
	diff := []byte("+++ b/go.mod\n+replace example.com/foo => ../foo\n")
	hits := CheckDiffContent(diff, rules)
	if len(hits) != 1 || hits[0].Rule != "no-go-mod-replace" || hits[0].File != "go.mod" {
		t.Fatalf("unexpected hits: %+v", hits)
	}
	cleanDiff := []byte("+++ b/README.md\n+replace nothing\n")
	if got := CheckDiffContent(cleanDiff, rules); len(got) != 0 {
		t.Fatalf("did not expect README.md match, got %+v", got)
	}
}

func TestNormalizeAutoMergeDenialReason(t *testing.T) {
	exact := []string{
		"effective_tier_not_tier0",
		"high_assurance_excluded",
		"auto_merge_disabled_by_policy",
		"min_confidence_unconfigured",
		"llm_edits_require_human_review",
		"touched_protected_paths",
		"missing_proof_results",
		"review_not_approved",
		"self_approval_forbidden",
		"review_diff_truncated",
		"sha_mismatch_across_change_ci_or_review",
		"main_branch_drifted",
	}
	for _, r := range exact {
		got, ok := NormalizeAutoMergeDenialReason(" " + r + " ")
		if !ok || got != r {
			t.Fatalf("NormalizeAutoMergeDenialReason(%q) = (%q, %v), want (%q, true)", r, got, ok, r)
		}
	}

	prefixCases := []struct {
		in   string
		want string
	}{
		{"unproven_criterion:c1", "unproven_criterion"},
		{"confidence_below_threshold:3<5", "confidence_below_threshold"},
		{"atomic_merge_failed:409 Conflict", "atomic_merge_failed"},
	}
	for _, tc := range prefixCases {
		got, ok := NormalizeAutoMergeDenialReason(tc.in)
		if !ok || got != tc.want {
			t.Fatalf("NormalizeAutoMergeDenialReason(%q) = (%q, %v), want (%q, true)", tc.in, got, ok, tc.want)
		}
	}

	for _, nonDenial := range []string{"", "allowed", "auto_merge_paused", "human_review_required", "unknown_reason"} {
		if got, ok := NormalizeAutoMergeDenialReason(nonDenial); ok || got != "" {
			t.Fatalf("NormalizeAutoMergeDenialReason(%q) = (%q, %v), want (\"\", false)", nonDenial, got, ok)
		}
	}
}

func TestSandboxHeartbeatContext(t *testing.T) {
	// Nil callback / missing callback must be safe no-ops.
	RecordSandboxPhase(nil, "Pending") //nolint:staticcheck // intentionally verifies nil-context safety
	RecordSandboxPhase(WithSandboxHeartbeat(t.Context(), nil), "Pending")

	var phases []string
	ctx := WithSandboxHeartbeat(context.Background(), func(phase string) {
		phases = append(phases, phase)
	})
	RecordSandboxPhase(ctx, "   ")
	RecordSandboxPhase(ctx, " Pending ")
	RecordSandboxPhase(ctx, "Active")
	if !slices.Equal(phases, []string{"Pending", "Active"}) {
		t.Fatalf("recorded phases = %v, want [Pending Active]", phases)
	}
}
