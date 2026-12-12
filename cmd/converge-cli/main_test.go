package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/divergedev/converge/pkg/activities"
	"github.com/divergedev/converge/pkg/audit"
	"github.com/divergedev/converge/pkg/converge"
)

func TestCLI_VersionAndErrors(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"version"}, &out, &errBuf); code != 0 || strings.TrimSpace(out.String()) != "converge dev" {
		t.Fatalf("unexpected version result code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := run(nil, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 on empty args, got %d", code)
	}
	if code := run([]string{"nope"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 on unknown command, got %d", code)
	}
}

func TestCLI_ValidateTrace(t *testing.T) {
	tmp := t.TempDir()
	validPath := filepath.Join(tmp, "valid.ndjson")
	validContent := strings.Join([]string{
		`{"action":"StartBuild","state":"BUILDING","attempt":1}`,
		`{"action":"FinishBuildAndTriggerCI","state":"VERIFYING","attempt":1}`,
		`{"action":"BeginPublishMR","state":"PUBLISHING","epoch":1}`,
		`{"action":"CommitPublishMR","state":"PUBLISHED","epoch":1}`,
		`{"action":"RecordReview","state":"PUBLISHED"}`,
		`{"action":"BeginAutoMerge","state":"MERGING","epoch":2}`,
		`{"action":"CommitAutoMerge","state":"MERGED","epoch":2}`,
	}, "\n")
	if err := os.WriteFile(validPath, []byte(validContent), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if code := run([]string{"validate-trace", validPath}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "valid trace (7 events)") {
		t.Fatalf("expected valid trace code=0, got %d out=%q err=%q", code, out.String(), errBuf.String())
	}

	badPath := filepath.Join(tmp, "invalid.ndjson")
	if err := os.WriteFile(badPath, []byte(`{"action":"CommitAutoMerge","state":"MERGED","epoch":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"validate-trace", badPath}, &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on invalid trace, got %d", code)
	}
}

func TestCLI_CheckGuard(t *testing.T) {
	tmp := t.TempDir()

	cleanDiff := filepath.Join(tmp, "clean.diff")
	if err := os.WriteFile(cleanDiff, []byte("diff --git a/pkg/foo.go b/pkg/foo.go\n--- a/pkg/foo.go\n+++ b/pkg/foo.go\n@@ -1 +1 @@\n-a\n+b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	if code := run([]string{"check-guard", cleanDiff}, &out, &errBuf); code != 0 {
		t.Fatalf("expected exit 0 on clean diff, got %d err=%q", code, errBuf.String())
	}

	violationDiff := filepath.Join(tmp, "bad.diff")
	if err := os.WriteFile(violationDiff, []byte("diff --git a/specs/foo.go b/specs/foo.go\n--- a/specs/foo.go\n+++ b/specs/foo.go\n@@ -1 +1 @@\n-a\n+b //nolint\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"check-guard", violationDiff, "--extra-protected=specs/"}, &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on policy violations, got %d out=%q", code, out.String())
	}
	if !strings.Contains(out.String(), `"clean": false`) {
		t.Fatalf("expected clean:false JSON report, got %s", out.String())
	}
}

func TestCLI_CheckDAG(t *testing.T) {
	tmp := t.TempDir()
	planPath := filepath.Join(tmp, "plan.json")
	steps := []converge.RepoStep{
		{RepoPath: "org/lib"},
		{RepoPath: "org/app", DependsOn: []string{"org/lib"}},
	}
	data, _ := json.Marshal(steps)
	if err := os.WriteFile(planPath, data, 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if code := run([]string{"check-dag", planPath}, &out, &errBuf); code != 0 {
		t.Fatalf("expected exit 0 on valid DAG, got %d err=%q", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "org/lib") || !strings.Contains(out.String(), "org/app") {
		t.Fatalf("expected sorted levels JSON, got %s", out.String())
	}

	badPlan := filepath.Join(tmp, "cycle.json")
	if err := os.WriteFile(badPlan, []byte(`[{"RepoPath":"a","DependsOn":["b"]},{"RepoPath":"b","DependsOn":["a"]}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"check-dag", badPlan}, &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on cyclic DAG, got %d", code)
	}
}

func TestCLI_VerifyAudit(t *testing.T) {
	auditPath := filepath.Join(t.TempDir(), "audit.ndjson")
	arch, closer, err := audit.NewFileArchiver(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := arch.Archive(t.Context(), activities.AuditRecord{Outcome: "MERGED"}); err != nil {
		t.Fatal(err)
	}
	_ = closer.Close()

	var out, errBuf bytes.Buffer
	if code := run([]string{"verify-audit", auditPath}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "valid audit chain (1 records)") {
		t.Fatalf("expected exit 0 on valid audit log, got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	raw, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(raw), `"MERGED"`, `"ESCALATED"`, 1)
	if err := os.WriteFile(auditPath, []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"verify-audit", auditPath}, &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on tampered audit log, got %d", code)
	}
}
