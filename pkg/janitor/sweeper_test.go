package janitor

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/divergedev/converge/pkg/activities"
)

func TestCompositeSweeper_SweepOrphanDraftsDryRunAndDelete(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC)

	oldTarDir := filepath.Join(root, "tarballs", "run-old")
	freshArtDir := filepath.Join(root, "artifacts", "run-fresh")
	if err := os.MkdirAll(oldTarDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(freshArtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldFile := filepath.Join(oldTarDir, "sha1.tar.gz")
	freshFile := filepath.Join(freshArtDir, "patch.diff")
	if err := os.WriteFile(oldFile, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(freshFile, []byte("fresh"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldTS := now.Add(-48 * time.Hour)
	if err := os.Chtimes(oldFile, oldTS, oldTS); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(oldTarDir, oldTS, oldTS); err != nil {
		t.Fatal(err)
	}
	freshTS := now.Add(-1 * time.Hour)
	if err := os.Chtimes(freshFile, freshTS, freshTS); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(freshArtDir, freshTS, freshTS); err != nil {
		t.Fatal(err)
	}

	sweeper := &CompositeSweeper{
		StorageRootDir: root,
		Now:            func() time.Time { return now },
	}
	ctx := t.Context()

	// DryRun reports targets without deleting.
	dryRes, err := sweeper.SweepOrphanDrafts(ctx, activities.JanitorSweepRequest{MaxAge: 24 * time.Hour, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if dryRes.Scanned != 2 || dryRes.Cleaned != 1 || dryRes.Skipped != 1 || !slices.Equal(dryRes.Targets, []string{"tarballs/run-old"}) {
		t.Fatalf("unexpected dry run result: %+v", dryRes)
	}
	if _, err := os.Stat(oldTarDir); err != nil {
		t.Fatalf("expected old dir preserved during DryRun: %v", err)
	}

	// Non-dry-run deletes old dir and keeps fresh dir.
	res, err := sweeper.SweepOrphanDrafts(ctx, activities.JanitorSweepRequest{MaxAge: 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if res.Cleaned != 1 || res.Skipped != 1 {
		t.Fatalf("unexpected sweep result: %+v", res)
	}
	if _, err := os.Stat(oldTarDir); !os.IsNotExist(err) {
		t.Fatalf("expected old dir removed, got err=%v", err)
	}
	if _, err := os.Stat(freshArtDir); err != nil {
		t.Fatalf("expected fresh dir retained: %v", err)
	}
}

func TestCompositeSweeper_CallbacksAndNilDefaults(t *testing.T) {
	ctx := t.Context()
	empty := &CompositeSweeper{}
	for _, fn := range []func(context.Context, activities.JanitorSweepRequest) (activities.JanitorSweepResult, error){
		empty.SweepOrphanDrafts,
		empty.SweepOrphanSandboxes,
		empty.SweepAbandonedChanges,
		empty.SweepResolvedDigests,
		empty.AuditHealth,
		empty.SweepStalePreviews,
	} {
		res, err := fn(ctx, activities.JanitorSweepRequest{MaxAge: time.Hour})
		if err != nil || res.Cleaned != 0 {
			t.Fatalf("unexpected nil-default result: %+v err=%v", res, err)
		}
	}

	sw := &CompositeSweeper{
		DraftsFn: func(ctx context.Context, req activities.JanitorSweepRequest) (activities.JanitorSweepResult, error) {
			return activities.JanitorSweepResult{Scanned: 5, Cleaned: 3}, nil
		},
		SandboxesFn: func(ctx context.Context, req activities.JanitorSweepRequest) (activities.JanitorSweepResult, error) {
			return activities.JanitorSweepResult{Scanned: 3, Cleaned: 2}, nil
		},
		AbandonedChangesFn: func(ctx context.Context, req activities.JanitorSweepRequest) (activities.JanitorSweepResult, error) {
			return activities.JanitorSweepResult{Scanned: 4, Cleaned: 1}, nil
		},
		ResolvedDigestsFn: func(ctx context.Context, req activities.JanitorSweepRequest) (activities.JanitorSweepResult, error) {
			return activities.JanitorSweepResult{Scanned: 2, Cleaned: 2}, nil
		},
		StalePreviewsFn: func(ctx context.Context, req activities.JanitorSweepRequest) (activities.JanitorSweepResult, error) {
			return activities.JanitorSweepResult{Scanned: 6, Cleaned: 4, Targets: []string{"preview-1"}}, nil
		},
	}
	var _ activities.PreviewSweeper = sw
	if r, err := sw.SweepOrphanDrafts(ctx, activities.JanitorSweepRequest{MaxAge: time.Hour}); err != nil || r.Cleaned != 3 {
		t.Fatalf("unexpected drafts callback sweep: %+v err=%v", r, err)
	}
	if r, err := sw.SweepOrphanSandboxes(ctx, activities.JanitorSweepRequest{}); err != nil || r.Cleaned != 2 {
		t.Fatalf("unexpected sandboxes sweep: %+v err=%v", r, err)
	}
	if r, err := sw.SweepAbandonedChanges(ctx, activities.JanitorSweepRequest{}); err != nil || r.Cleaned != 1 {
		t.Fatalf("unexpected abandoned sweep: %+v err=%v", r, err)
	}
	if r, err := sw.SweepResolvedDigests(ctx, activities.JanitorSweepRequest{}); err != nil || r.Cleaned != 2 {
		t.Fatalf("unexpected digests sweep: %+v err=%v", r, err)
	}
	if r, err := sw.SweepStalePreviews(ctx, activities.JanitorSweepRequest{MaxAge: 4 * time.Hour}); err != nil || r.Cleaned != 4 || r.Scanned != 6 {
		t.Fatalf("unexpected stale previews sweep: %+v err=%v", r, err)
	}
}
