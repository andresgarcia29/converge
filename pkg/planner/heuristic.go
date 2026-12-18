package planner

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/divergedev/converge/pkg/converge"
)

// HeuristicPlanner implements a deterministic zero-LLM SpecPlanner for offline OSS runs and tests.
type HeuristicPlanner struct{}

// NewHeuristicPlanner creates a HeuristicPlanner.
func NewHeuristicPlanner() *HeuristicPlanner {
	return &HeuristicPlanner{}
}

// PlanTurn deterministically generates a problem statement, structured clarification cards,
// non-goals, acceptance criteria, and a repo DAG execution plan.
func (p *HeuristicPlanner) PlanTurn(_ context.Context, req PlanRequest) (PlanResponse, error) {
	repos := slices.Clone(req.TargetRepos)
	if len(repos) == 0 && req.CurrentDraft != nil {
		repos = slices.Clone(req.CurrentDraft.TargetRepos)
	}

	effectiveTier := req.RequestedTier
	if effectiveTier == converge.AutonomyTierUnspecified {
		effectiveTier = converge.AutonomyTier1Scoped
	}
	if len(repos) > 1 && effectiveTier < converge.AutonomyTier2MultiRepo {
		effectiveTier = converge.AutonomyTier2MultiRepo
	}
	if strings.EqualFold(req.Lane, "HIGH_ASSURANCE") && effectiveTier < converge.AutonomyTier3HighAssurance {
		effectiveTier = converge.AutonomyTier3HighAssurance
	}

	requiresAck := effectiveTier >= converge.AutonomyTier2MultiRepo ||
		strings.EqualFold(req.Lane, "SPEC") ||
		strings.EqualFold(req.Lane, "HIGH_ASSURANCE")

	steps := make([]ExecutionStep, 0, len(repos))
	var prevStepID string
	for idx, repo := range repos {
		stepID := fmt.Sprintf("step-%d", idx+1)
		var deps []string
		if prevStepID != "" && len(repos) > 1 {
			deps = []string{prevStepID}
		}
		proofs := []string{"test", "ci"}
		if effectiveTier >= converge.AutonomyTier3HighAssurance {
			proofs = append(proofs, "scan", "tla_model")
		}
		steps = append(steps, ExecutionStep{
			StepID:             stepID,
			RepoPath:           repo,
			DependsOn:          deps,
			RequiredProofKinds: proofs,
			Summary:            fmt.Sprintf("Execute verified change in %s", repo),
		})
		prevStepID = stepID
	}

	criteria := []AcceptanceCriterion{
		{
			ID:                 "crit-tests",
			Description:        "All unit and integration test suites pass with zero regressions.",
			RequiredProofKinds: []string{"test", "ci"},
		},
	}
	if len(req.Sources) > 0 {
		criteria = append(criteria, AcceptanceCriterion{
			ID:                 "crit-sources",
			Description:        fmt.Sprintf("Satisfy attached context requirements (%d pinned sources).", len(req.Sources)),
			RequiredProofKinds: []string{"ci"},
		})
	}

	var promptSummary strings.Builder
	promptSummary.WriteString(strings.TrimSpace(req.Title))
	for _, m := range req.Messages {
		if m.Role == "human" && strings.TrimSpace(m.BodyMarkdown) != "" {
			if promptSummary.Len() > 0 {
				promptSummary.WriteString("\n")
			}
			promptSummary.WriteString(strings.TrimSpace(m.BodyMarkdown))
		}
	}
	if strings.TrimSpace(req.Feedback) != "" {
		promptSummary.WriteString("\nRevision feedback: ")
		promptSummary.WriteString(strings.TrimSpace(req.Feedback))
	}

	constraints := []string{
		fmt.Sprintf("Enforce data_region=%s residency boundaries", nonEmptyOr(req.DataRegion, "single-cell")),
		"Fail-closed DLP and SHA-pinned merge verification required",
	}
	for _, q := range req.Clarifications {
		if q.Answered {
			constraints = append(constraints, fmt.Sprintf("Clarification %s: %s %s", q.ID, q.SelectedOptionID, q.FreeTextAnswer))
		}
	}

	clarifications := slices.Clone(req.Clarifications)
	if len(clarifications) == 0 && (strings.EqualFold(req.Lane, "SPEC") || strings.EqualFold(req.Lane, "HIGH_ASSURANCE")) {
		clarifications = []ClarificationQuestion{
			{
				ID:     "q-rollout-strategy",
				Prompt: "Choose rollout and verification strategy for target repositories:",
				Options: []ClarificationOption{
					{ID: "opt-staged", Label: "Staged with human review", Description: "Open draft PRs, require interactive approval before merge", Recommended: true},
					{ID: "opt-canary", Label: "Wave canary verification", Description: "Verify canary repo first before expanding wave"},
				},
			},
		}
	}

	draft := SpecDraft{
		ProblemStatement: promptSummary.String(),
		NonGoals: []string{
			"Bypassing CODEOWNERS or branch protection",
			"Ingesting or logging raw PHI/PII outside approved staging",
		},
		Constraints: constraints,
		TargetRepos: repos,
	}
	plan := ExecutionPlan{
		EffectiveTier:          effectiveTier,
		RequiresHumanPlanAck:   requiresAck,
		Steps:                  steps,
		Criteria:               criteria,
		EstimatedSpendCentsUSD: int32(max(50, len(repos)*150)),
	}
	draft.SpecSHA256 = ComputeSpecSHA256(draft, plan)

	reply := fmt.Sprintf(
		"Prepared **%s** spec (SHA `%s`, effective tier `%d`, %d repo steps). Review the draft spec and execution DAG before freezing.",
		nonEmptyOr(req.Lane, "SPEC"),
		draft.SpecSHA256[:min(12, len(draft.SpecSHA256))],
		effectiveTier,
		len(steps),
	)

	return PlanResponse{
		ReplyMarkdown:  reply,
		Clarifications: clarifications,
		DraftSpec:      draft,
		Plan:           plan,
		SpendCents:     0,
	}, nil
}

func nonEmptyOr(val, fallback string) string {
	if trimmed := strings.TrimSpace(val); trimmed != "" {
		return trimmed
	}
	return fallback
}
