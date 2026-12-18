package driver

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// EscalationRung defines one deterministic, single-track driver/model tier on the escalation ladder.
type EscalationRung struct {
	ID                    string `json:"id" yaml:"id"`
	Label                 string `json:"label" yaml:"label"`
	Driver                string `json:"driver" yaml:"driver"`
	Model                 string `json:"model" yaml:"model"`
	CodemodOnly           bool   `json:"codemodOnly" yaml:"codemod_only"`
	DefaultBudgetCentsUSD int32  `json:"defaultBudgetCentsUsd" yaml:"default_budget_cents_usd"`
	MaxBudgetCentsUSD     int32  `json:"maxBudgetCentsUsd" yaml:"max_budget_cents_usd"`
	Rank                  int    `json:"rank" yaml:"rank"`
}

// EscalationLadder enforces monotonic forward-only driver/model escalation across rungs.
type EscalationLadder struct {
	rungs []EscalationRung
}

// DefaultLadder returns the built-in OSS single-track progression:
// codemod -> flash -> pro -> claude.
func DefaultLadder() *EscalationLadder {
	return &EscalationLadder{
		rungs: []EscalationRung{
			{
				ID:                    "codemod",
				Label:                 "Deterministic Codemod",
				Driver:                "codemod",
				Model:                 "",
				CodemodOnly:           true,
				DefaultBudgetCentsUSD: 0,
				MaxBudgetCentsUSD:     50,
				Rank:                  0,
			},
			{
				ID:                    "flash",
				Label:                 "Fast Tier Model",
				Driver:                "pi",
				Model:                 "gemini-2.5-flash",
				CodemodOnly:           false,
				DefaultBudgetCentsUSD: 150,
				MaxBudgetCentsUSD:     500,
				Rank:                  1,
			},
			{
				ID:                    "pro",
				Label:                 "Reasoning Tier Model",
				Driver:                "pi",
				Model:                 "gemini-2.5-pro",
				CodemodOnly:           false,
				DefaultBudgetCentsUSD: 500,
				MaxBudgetCentsUSD:     1500,
				Rank:                  2,
			},
			{
				ID:                    "claude",
				Label:                 "Frontier High-Assurance Model",
				Driver:                "claude",
				Model:                 "claude-sonnet-4",
				CodemodOnly:           false,
				DefaultBudgetCentsUSD: 1000,
				MaxBudgetCentsUSD:     2500,
				Rank:                  3,
			},
		},
	}
}

// NewEscalationLadder constructs a validated EscalationLadder from explicit rungs ordered by Rank.
func NewEscalationLadder(rungs []EscalationRung) (*EscalationLadder, error) {
	if len(rungs) == 0 {
		return nil, errors.New("driver: escalation ladder requires at least one rung")
	}
	copied := make([]EscalationRung, 0, len(rungs))
	seen := make(map[string]struct{}, len(rungs))
	for i, r := range rungs {
		r.ID = strings.ToLower(strings.TrimSpace(r.ID))
		if r.ID == "" {
			return nil, fmt.Errorf("driver: escalation rung %d missing id", i)
		}
		if _, dup := seen[r.ID]; dup {
			return nil, fmt.Errorf("driver: duplicate escalation rung id %q", r.ID)
		}
		seen[r.ID] = struct{}{}
		copied = append(copied, r)
	}
	sort.SliceStable(copied, func(i, j int) bool {
		return copied[i].Rank < copied[j].Rank
	})
	for i := range copied {
		copied[i].Rank = i
	}
	return &EscalationLadder{rungs: copied}, nil
}

// Rungs returns a defensive copy of all ladder rungs in ascending Rank order.
func (l *EscalationLadder) Rungs() []EscalationRung {
	if l == nil {
		return nil
	}
	return slices.Clone(l.rungs)
}

// GetRung looks up a rung by ID case-insensitively.
func (l *EscalationLadder) GetRung(id string) (EscalationRung, bool) {
	if l == nil {
		return EscalationRung{}, false
	}
	want := strings.ToLower(strings.TrimSpace(id))
	if want == "" {
		return EscalationRung{}, false
	}
	for _, r := range l.rungs {
		if strings.EqualFold(r.ID, want) {
			return r, true
		}
	}
	return EscalationRung{}, false
}

// ResolveCurrent identifies the current rung from explicit ID, driver/model, or initial baseline.
func (l *EscalationLadder) ResolveCurrent(currentID, currentDriver, currentModel string) (EscalationRung, bool) {
	if r, ok := l.GetRung(currentID); ok {
		return r, true
	}
	drv := strings.ToLower(strings.TrimSpace(currentDriver))
	mdl := strings.ToLower(strings.TrimSpace(currentModel))
	if drv == "" && mdl == "" {
		return EscalationRung{}, false
	}
	for _, r := range l.rungs {
		rDrv := strings.ToLower(strings.TrimSpace(r.Driver))
		rMdl := strings.ToLower(strings.TrimSpace(r.Model))
		if mdl != "" && rMdl != "" && strings.EqualFold(rMdl, mdl) && (drv == "" || strings.EqualFold(rDrv, drv)) {
			return r, true
		}
	}
	for _, r := range l.rungs {
		if drv != "" && strings.EqualFold(strings.TrimSpace(r.Driver), drv) {
			return r, true
		}
	}
	return EscalationRung{}, false
}

// NextRung advances monotonically one step up the single-track ladder.
// Returns (EscalationRung{}, false) when already at the highest rung.
func (l *EscalationLadder) NextRung(currentID, currentDriver, currentModel string) (EscalationRung, bool) {
	if l == nil || len(l.rungs) == 0 {
		return EscalationRung{}, false
	}
	cur, ok := l.ResolveCurrent(currentID, currentDriver, currentModel)
	if !ok {
		if strings.TrimSpace(currentDriver) == "" && strings.TrimSpace(currentModel) == "" && strings.TrimSpace(currentID) == "" {
			if len(l.rungs) > 1 {
				return l.rungs[1], true
			}
		}
		return l.rungs[0], true
	}
	nextIdx := cur.Rank + 1
	if nextIdx >= len(l.rungs) {
		return EscalationRung{}, false
	}
	return l.rungs[nextIdx], true
}

// ValidateTarget checks that targetID exists on the ladder and does not downgrade below current.
func (l *EscalationLadder) ValidateTarget(currentID, currentDriver, currentModel, targetID string) (EscalationRung, error) {
	target, ok := l.GetRung(targetID)
	if !ok {
		return EscalationRung{}, fmt.Errorf("driver: unknown escalation rung %q", targetID)
	}
	if cur, hasCur := l.ResolveCurrent(currentID, currentDriver, currentModel); hasCur {
		if target.Rank <= cur.Rank {
			return EscalationRung{}, fmt.Errorf("driver: monotonic escalation requires rung higher than %q (rank %d), got %q (rank %d)", cur.ID, cur.Rank, target.ID, target.Rank)
		}
	}
	return target, nil
}
