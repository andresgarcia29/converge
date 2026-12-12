package policy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStore_PolicyResolutionAndFailClosedDefaults(t *testing.T) {
	raw := `{
		"highAssurancePatterns": ["regulated/", "payments-*", "critical/ledger"],
		"teams": {
			"platform": ["platform/svc-b", "platform/svc-a"]
		},
		"repos": {
			"platform/svc-a": {
				"RepoPath": "platform/svc-a",
				"AllowAutoMerge": true,
				"AllowLLMAutoMerge": true,
				"MinConfidence": 4
			},
			"regulated/core": {
				"RepoPath": "regulated/core",
				"AllowAutoMerge": true,
				"AllowLLMAutoMerge": true,
				"MinConfidence": 5
			}
		}
	}`

	store, err := LoadFromReader(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("LoadFromReader failed: %v", err)
	}

	ctx := t.Context()

	// Configured normal repo retains policy.
	polA, err := store.ResolveRepoPolicy(ctx, "platform/svc-a")
	if err != nil {
		t.Fatal(err)
	}
	if polA.HighAssuranceExcluded || !polA.AllowAutoMerge || !polA.AllowLLMAutoMerge || polA.MinConfidence != 4 {
		t.Fatalf("unexpected policy for platform/svc-a: %+v", polA)
	}

	// High-assurance pattern overrides explicit AllowAutoMerge=true.
	for _, repo := range []string{"regulated/core", "team/payments-gateway", "critical/ledger"} {
		pol, err := store.ResolveRepoPolicy(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		if !pol.HighAssuranceExcluded || pol.AllowAutoMerge || pol.AllowLLMAutoMerge {
			t.Fatalf("expected high-assurance fail-closed for %q, got %+v", repo, pol)
		}
	}

	// Unknown repo fails closed.
	unknown, err := store.ResolveRepoPolicy(ctx, "team/unregistered")
	if err != nil {
		t.Fatal(err)
	}
	if unknown.AllowAutoMerge || unknown.AllowLLMAutoMerge || unknown.MinConfidence != 0 {
		t.Fatalf("unknown repo must fail closed, got %+v", unknown)
	}

	// Team repo lookup returns sorted defensive copy.
	repos, err := store.ListTargetRepos(ctx, "platform")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"platform/svc-a", "platform/svc-b"}
	if !slices.Equal(repos, want) {
		t.Fatalf("got team repos %v, want %v", repos, want)
	}
	repos[0] = "mutated"
	again, err := store.ListTargetRepos(ctx, "platform")
	if err != nil || !slices.Equal(again, want) {
		t.Fatalf("expected defensive copy, got %v err=%v", again, err)
	}
}

func TestFileControlFlagsProvider(t *testing.T) {
	ctx := t.Context()
	tmp := t.TempDir()

	// Valid file
	validPath := filepath.Join(tmp, "flags.json")
	if err := os.WriteFile(validPath, []byte(`{"paused":false,"autoMergePaused":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	flags, err := FileControlFlagsProvider{Path: validPath}.GetControlFlags(ctx)
	if err != nil || flags.Paused || !flags.AutoMergePaused {
		t.Fatalf("unexpected valid flags=%+v err=%v", flags, err)
	}

	// Missing file fail-closed vs default
	missingPath := filepath.Join(tmp, "missing.json")
	closed, err := FileControlFlagsProvider{Path: missingPath, FailClosedOnMissing: true}.GetControlFlags(ctx)
	if err != nil || !closed.Paused || !closed.AutoMergePaused {
		t.Fatalf("expected paused=true when FailClosedOnMissing=true, got %+v err=%v", closed, err)
	}
	open, err := FileControlFlagsProvider{Path: missingPath, FailClosedOnMissing: false}.GetControlFlags(ctx)
	if err != nil || open.Paused || open.AutoMergePaused {
		t.Fatalf("expected default false when FailClosedOnMissing=false, got %+v err=%v", open, err)
	}

	// Corrupt JSON returns error
	corruptPath := filepath.Join(tmp, "corrupt.json")
	if err := os.WriteFile(corruptPath, []byte(`{not-json`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (FileControlFlagsProvider{Path: corruptPath}).GetControlFlags(ctx); err == nil {
		t.Fatal("expected error for corrupt control flags JSON")
	}
}

func TestExamples_PolicyAndFlagsParseCleanly(t *testing.T) {
	st, err := LoadFromFile(filepath.Join("..", "..", "examples", "policy.json"))
	if err != nil {
		t.Fatalf("failed loading examples/policy.json: %v", err)
	}
	pol, err := st.ResolveRepoPolicy(t.Context(), "security/auth")
	if err != nil || !pol.HighAssuranceExcluded || pol.AllowAutoMerge {
		t.Fatalf("expected security/auth fail-closed in example policy, got %+v err=%v", pol, err)
	}

	flags, err := (FileControlFlagsProvider{Path: filepath.Join("..", "..", "examples", "flags.json"), FailClosedOnMissing: true}).GetControlFlags(t.Context())
	if err != nil || flags.Paused || flags.AutoMergePaused {
		t.Fatalf("unexpected examples/flags.json values: %+v err=%v", flags, err)
	}
}
