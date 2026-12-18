package driver

import "testing"

func TestEscalationLadder_MonotonicProgression(t *testing.T) {
	ladder := DefaultLadder()
	rungs := ladder.Rungs()
	if len(rungs) != 4 {
		t.Fatalf("expected 4 default rungs, got %d", len(rungs))
	}

	r1, ok := ladder.NextRung("codemod", "", "")
	if !ok || r1.ID != "flash" {
		t.Fatalf("expected codemod -> flash, got %+v ok=%v", r1, ok)
	}
	r2, ok := ladder.NextRung("", r1.Driver, r1.Model)
	if !ok || r2.ID != "pro" {
		t.Fatalf("expected flash -> pro, got %+v ok=%v", r2, ok)
	}
	r3, ok := ladder.NextRung("", r2.Driver, r2.Model)
	if !ok || r3.ID != "claude" {
		t.Fatalf("expected pro -> claude, got %+v ok=%v", r3, ok)
	}
	if _, ok := ladder.NextRung("claude", "", ""); ok {
		t.Fatal("expected no rung above claude")
	}

	// Downgrade or same-rung target must be rejected fail-closed.
	if _, err := ladder.ValidateTarget("pro", "", "", "flash"); err == nil {
		t.Fatal("expected downgrade pro -> flash to fail")
	}
	if _, err := ladder.ValidateTarget("pro", "", "", "pro"); err == nil {
		t.Fatal("expected lateral pro -> pro to fail")
	}
	if got, err := ladder.ValidateTarget("flash", "", "", "claude"); err != nil || got.ID != "claude" {
		t.Fatalf("expected flash -> claude to succeed, got %+v err=%v", got, err)
	}
}
