package activities

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"go.temporal.io/sdk/temporal"
)

type spyMilestoneNotifier struct {
	events []MilestoneEvent
}

func (s *spyMilestoneNotifier) NotifyMilestone(_ context.Context, ev MilestoneEvent) error {
	s.events = append(s.events, ev)
	return nil
}

func TestActivities_NotifyMilestoneZeroFreeTextAndNilSafe(t *testing.T) {
	// Ensure MilestoneEvent contains zero free-text / snippet fields.
	typ := reflect.TypeOf(MilestoneEvent{})
	for _, disallowed := range []string{"Summary", "Body", "Prompt", "Diff", "Snippet", "Reason", "IntentSummary"} {
		if _, ok := typ.FieldByName(disallowed); ok {
			t.Fatalf("MilestoneEvent must not expose free-text field %q", disallowed)
		}
	}

	// Nil Milestones notifier is a clean no-op for valid bounded events.
	nilActs := &Activities{}
	if err := nilActs.NotifyMilestone(context.Background(), MilestoneEvent{
		EventID:    "ev-1",
		MissionID:  "m-1",
		Stage:      MilestoneStagePlanReady,
		DataRegion: "us-central1",
	}); err != nil {
		t.Fatalf("expected nil Milestones no-op, got %v", err)
	}

	// Invalid stage or missing IDs fail closed with ERR_MILESTONE_INVALID.
	err := nilActs.NotifyMilestone(context.Background(), MilestoneEvent{
		EventID:   "ev-bad",
		MissionID: "m-1",
		Stage:     MilestoneStage("UNKNOWN"),
	})
	var appErr *temporal.ApplicationError
	if !errors.As(err, &appErr) || appErr.Type() != "ERR_MILESTONE_INVALID" {
		t.Fatalf("expected ERR_MILESTONE_INVALID, got %v", err)
	}

	// Valid event strips URL query params/userinfo before delivery.
	spy := &spyMilestoneNotifier{}
	acts := &Activities{Milestones: spy}
	if err := acts.NotifyMilestone(context.Background(), MilestoneEvent{
		EventID:    "ev-2",
		WorkflowID: "wf-2",
		RepoPath:   "github.com/org/api",
		Stage:      MilestoneStageConverged,
		Outcome:    "CONVERGED",
		DataRegion: "us-central1",
		StudioURL:  "https://user:secret@studio.example.com/ui/?token=abc#frag",
		ChangeURL:  "https://github.com/org/api/pull/9?token=xyz",
		OccurredAt: time.Unix(1700000000, 0).UTC(),
	}); err != nil {
		t.Fatalf("NotifyMilestone failed: %v", err)
	}
	if len(spy.events) != 1 {
		t.Fatalf("expected 1 milestone event, got %d", len(spy.events))
	}
	got := spy.events[0]
	if got.StudioURL != "https://studio.example.com/ui/" || got.ChangeURL != "https://github.com/org/api/pull/9" {
		t.Fatalf("expected sanitized URLs without tokens/userinfo, got %+v", got)
	}
	raw, _ := json.Marshal(got)
	if len(raw) == 0 {
		t.Fatal("expected non-empty JSON")
	}
}
