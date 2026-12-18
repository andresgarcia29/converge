package planner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/divergedev/converge/pkg/converge"
	"github.com/divergedev/converge/pkg/ingest"
)

// ClarificationOption is one structured choice on a planner clarification question card.
type ClarificationOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
}

// ClarificationQuestion captures an interactive question raised by SpecPlanner.
type ClarificationQuestion struct {
	ID               string                `json:"id"`
	Prompt           string                `json:"prompt"`
	Options          []ClarificationOption `json:"options,omitempty"`
	SelectedOptionID string                `json:"selectedOptionId,omitempty"`
	FreeTextAnswer   string                `json:"freeTextAnswer,omitempty"`
	Answered         bool                  `json:"answered"`
}

// SpecDraft defines the structured specification distilled during mission planning.
type SpecDraft struct {
	ProblemStatement string   `json:"problemStatement"`
	NonGoals         []string `json:"nonGoals,omitempty"`
	Constraints      []string `json:"constraints,omitempty"`
	TargetRepos      []string `json:"targetRepos,omitempty"`
	SpecSHA256       string   `json:"specSha256,omitempty"`
	Frozen           bool     `json:"frozen"`
}

// ExecutionStep represents one step in the Mission DAG execution plan.
type ExecutionStep struct {
	StepID             string   `json:"stepId"`
	RepoPath           string   `json:"repoPath"`
	DependsOn          []string `json:"dependsOn,omitempty"`
	RequiredProofKinds []string `json:"requiredProofKinds,omitempty"`
	Command            string   `json:"command,omitempty"`
	Summary            string   `json:"summary,omitempty"`
}

// AcceptanceCriterion defines one structured acceptance criterion in an ExecutionPlan.
type AcceptanceCriterion struct {
	ID                 string   `json:"id"`
	Description        string   `json:"description"`
	RequiredProofKinds []string `json:"requiredProofKinds,omitempty"`
}

// ExecutionPlan captures the planner-proposed tier, approval gate requirement, and DAG steps.
type ExecutionPlan struct {
	EffectiveTier          converge.AutonomyTier `json:"effectiveTier"`
	RequiresHumanPlanAck   bool                  `json:"requiresHumanPlanAck"`
	Steps                  []ExecutionStep       `json:"steps,omitempty"`
	Criteria               []AcceptanceCriterion `json:"criteria,omitempty"`
	EstimatedSpendCentsUSD int32                 `json:"estimatedSpendCentsUsd,omitempty"`
}

// PlanMessage summarizes a prior turn in the mission conversation.
type PlanMessage struct {
	Role         string `json:"role"`
	BodyMarkdown string `json:"bodyMarkdown"`
}

// PlanRequest supplies sanitized, untrusted-framed context for one SpecPlanner turn.
type PlanRequest struct {
	MissionID      string                  `json:"missionId"`
	Title          string                  `json:"title"`
	Lane           string                  `json:"lane"` // FAST | SPEC | HIGH_ASSURANCE
	RequestedTier  converge.AutonomyTier   `json:"requestedTier"`
	DataRegion     string                  `json:"dataRegion"`
	Team           string                  `json:"team"`
	TenantID       string                  `json:"tenantId,omitempty"`
	TargetRepos    []string                `json:"targetRepos,omitempty"`
	Messages       []PlanMessage           `json:"messages,omitempty"`
	Sources        []ingest.SourceSnapshot `json:"sources,omitempty"`
	Clarifications []ClarificationQuestion `json:"clarifications,omitempty"`
	CurrentDraft   *SpecDraft              `json:"currentDraft,omitempty"`
	BudgetCents    int32                   `json:"budgetCents,omitempty"`
	Feedback       string                  `json:"feedback,omitempty"`
}

// PlanResponse returns the planner reply, clarification cards, updated draft spec, and DAG plan.
type PlanResponse struct {
	ReplyMarkdown  string                  `json:"replyMarkdown"`
	Clarifications []ClarificationQuestion `json:"clarifications,omitempty"`
	DraftSpec      SpecDraft               `json:"draftSpec"`
	Plan           ExecutionPlan           `json:"plan"`
	SpendCents     int32                   `json:"spendCents"`
}

// SpecPlanner generates and refines structured specs and DAG plans from bounded mission context.
type SpecPlanner interface {
	PlanTurn(ctx context.Context, req PlanRequest) (PlanResponse, error)
}

// ComputeSpecSHA256 computes a canonical SHA-256 digest over draft (ignoring Volatile Frozen/SHA) and plan.
func ComputeSpecSHA256(draft SpecDraft, plan ExecutionPlan) string {
	d := draft
	d.SpecSHA256 = ""
	d.Frozen = false
	payload, _ := json.Marshal(struct {
		Draft SpecDraft     `json:"draft"`
		Plan  ExecutionPlan `json:"plan"`
	}{
		Draft: d,
		Plan:  plan,
	})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}
