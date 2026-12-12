package audit

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/divergedev/converge/pkg/activities"
	"github.com/divergedev/converge/pkg/converge"
)

func TestNDJSONArchiver_ChainVerifyAndTamperDetection(t *testing.T) {
	var buf bytes.Buffer
	arch := NewNDJSONArchiver(&buf)
	ctx := t.Context()

	ts := time.Date(2026, 12, 11, 18, 0, 0, 0, time.UTC)
	for i, outcome := range []string{"MERGED", "ESCALATED", "CANCELLED"} {
		err := arch.Archive(ctx, activities.AuditRecord{
			Timestamp: ts.Add(time.Duration(i) * time.Minute),
			Order: converge.WorkOrder{
				RunID:  "run-" + outcome,
				Tier:   converge.AutonomyTier0Automated,
				Team:   "platform",
				Driver: "agy",
			},
			Proof: converge.ProofBundle{
				RepoPath: "platform/svc",
				HeadSHA:  "head-" + outcome,
			},
			Outcome:  outcome,
			ChangeID: "12",
		})
		if err != nil {
			t.Fatalf("archive %d failed: %v", i, err)
		}
	}

	n, err := VerifyChain(bytes.NewReader(buf.Bytes()))
	if err != nil || n != 3 {
		t.Fatalf("expected valid chain with 3 records, got n=%d err=%v", n, err)
	}

	// Empty stream has 0 records and intact chain.
	if emptyN, err := VerifyChain(strings.NewReader("")); err != nil || emptyN != 0 {
		t.Fatalf("expected 0 records for empty stream, got n=%d err=%v", emptyN, err)
	}

	// Tamper with outcome field -> ErrChainBroken
	tampered := strings.Replace(buf.String(), `"ESCALATED"`, `"MERGED"`, 1)
	if _, err := VerifyChain(strings.NewReader(tampered)); !errors.Is(err, ErrChainBroken) {
		t.Fatalf("expected ErrChainBroken on field tamper, got %v", err)
	}

	// Delete middle line -> ErrChainBroken
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	missingMiddle := lines[0] + "\n" + lines[2] + "\n"
	if _, err := VerifyChain(strings.NewReader(missingMiddle)); !errors.Is(err, ErrChainBroken) {
		t.Fatalf("expected ErrChainBroken on deleted middle line, got %v", err)
	}
}

func TestFileArchiver_ResumeAndRace(t *testing.T) {
	p := filepath.Join(t.TempDir(), "audit.ndjson")
	arch, closer, err := NewFileArchiver(p)
	if err != nil {
		t.Fatalf("NewFileArchiver failed: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_ = arch.Archive(t.Context(), activities.AuditRecord{
				Outcome: "MERGED",
				Reason:  "concurrent",
			})
		}(i)
	}
	wg.Wait()
	if err := closer.Close(); err != nil {
		t.Fatal(err)
	}

	// Re-open same file and append one more record, extending the chain.
	arch2, closer2, err := NewFileArchiver(p)
	if err != nil {
		t.Fatalf("reopen NewFileArchiver failed: %v", err)
	}
	if err := arch2.Archive(t.Context(), activities.AuditRecord{Outcome: "ESCALATED"}); err != nil {
		t.Fatalf("append failed: %v", err)
	}
	if err := closer2.Close(); err != nil {
		t.Fatal(err)
	}

	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	n, err := VerifyChain(f)
	if err != nil || n != 9 {
		t.Fatalf("expected 9 intact records across reopen, got n=%d err=%v", n, err)
	}
}
