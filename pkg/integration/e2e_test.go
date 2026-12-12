package integration_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/divergedev/converge/pkg/activities"
	"github.com/divergedev/converge/pkg/audit"
	"github.com/divergedev/converge/pkg/converge"
	"github.com/divergedev/converge/pkg/egress"
	"github.com/divergedev/converge/pkg/inspector"
	"github.com/divergedev/converge/pkg/policy"
	"github.com/divergedev/converge/pkg/sandbox"
	"github.com/divergedev/converge/pkg/storage"
	"github.com/divergedev/converge/pkg/vcs"
	"github.com/divergedev/converge/pkg/workflows"
	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/testsuite"
)

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=seed",
		"GIT_COMMITTER_NAME=seed",
		"GIT_AUTHOR_EMAIL=seed@example.invalid",
		"GIT_COMMITTER_EMAIL=seed@example.invalid",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func makeRepoTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o644,
			Size: int64(len(body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestIntegration_FiveRoleRepoTaskEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	bareDir := filepath.Join(tmp, "origin.git")
	seedDir := filepath.Join(tmp, "seed")
	mustGit(t, tmp, "init", "--bare", bareDir)
	mustGit(t, tmp, "clone", bareDir, seedDir)
	if err := os.WriteFile(filepath.Join(seedDir, "hello.txt"), []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, seedDir, "add", "hello.txt")
	mustGit(t, seedDir, "commit", "-m", "initial commit")
	mainSHA := mustGit(t, seedDir, "rev-parse", "HEAD")
	mustGit(t, seedDir, "push", "origin", "HEAD:refs/heads/main")

	const runID = "e2e-run-1"
	store, err := storage.NewSignedLocalStore(storage.Config{
		RootDir:       filepath.Join(tmp, "store"),
		SigningSecret: "integration-store-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	storageSrv := httptest.NewServer(store)
	defer storageSrv.Close()
	store.SetBaseURL(storageSrv.URL)

	tarBytes := makeRepoTarGz(t, map[string]string{"hello.txt": "before\n"})
	if err := store.PutTarball(runID, "team/svc", mainSHA, tarBytes); err != nil {
		t.Fatal(err)
	}

	var (
		mu             sync.Mutex
		pushedHeadSHA  string
		mergedWithSHA  string
		openedMRBranch string
	)

	gitlabSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/team/svc/repository/branches/main":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"commit": map[string]string{"id": mainSHA},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/team/svc/merge_requests":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			branch := body["source_branch"]
			headSHA := mustGit(t, bareDir, "rev-parse", "refs/heads/"+branch)
			mu.Lock()
			openedMRBranch = branch
			pushedHeadSHA = headSHA
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"iid": 101})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/team/svc/merge_requests/101":
			mu.Lock()
			headSHA := pushedHeadSHA
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"iid":   101,
				"title": "Draft: update greeting",
				"sha":   headSHA,
				"author": map[string]string{
					"username": "converge-bot",
				},
				"head_pipeline": map[string]string{
					"status": "success",
					"sha":    headSHA,
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/team/svc/merge_requests/101/merge":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			wantSHA := pushedHeadSHA
			mergedWithSHA = body["sha"]
			mu.Unlock()
			if body["sha"] != wantSHA {
				http.Error(w, "sha mismatch", http.StatusConflict)
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer gitlabSrv.Close()

	gl, err := vcs.NewGitLabProvider(vcs.GitLabConfig{
		BaseURL: gitlabSrv.URL,
		Token:   "integration-gl-token",
	})
	if err != nil {
		t.Fatal(err)
	}
	rateVCS := vcs.NewRateLimitedVCSProvider(gl, vcs.RateLimitConfig{
		RequestsPerSecond: 1000,
		Burst:             20,
		MaxRetries:        2,
		InitialBackoff:    time.Millisecond,
	})

	polStore, err := policy.LoadFromReader(strings.NewReader(`{
		"highAssurancePatterns": [],
		"teams": {"team": ["team/svc"]},
		"repos": {
			"team/svc": {
				"RepoPath": "team/svc",
				"AllowAutoMerge": true,
				"AllowLLMAutoMerge": false,
				"MinConfidence": 4
			}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}

	budgetStore := egress.NewNonceBudgetStore()
	var auditBuf, traceBuf bytes.Buffer

	acts := &activities.Activities{
		VCS: rateVCS,
		Sandbox: sandbox.NewCommandSandboxExecutor(sandbox.CommandSandboxConfig{
			NonceLookup: budgetStore.NonceForRun,
		}),
		Policy:  polStore,
		Store:   store,
		Budget:  budgetStore,
		Control: policy.FileControlFlagsProvider{},
		Inspector: &inspector.PatchInspector{
			Fetcher: store,
			Pusher: &inspector.LocalGitBranchPusher{
				RepoURLFor: func(repoPath string) string { return bareDir },
			},
			DiffRules:           inspector.DefaultDiffContentRules(),
			BlockOnDiffRuleHits: true,
		},
		Poller:    gl,
		Auditor:   audit.NewNDJSONArchiver(&auditBuf),
		TraceSink: converge.NewNDJSONTraceSink(&traceBuf),
	}

	var ts testsuite.WorkflowTestSuite
	env := ts.NewTestWorkflowEnvironment()
	env.RegisterActivity(acts)

	var epoch atomic.Uint64
	env.OnSignalExternalWorkflow(
		mock.Anything, mock.Anything, mock.Anything, workflows.SignalAcquireLease, mock.Anything,
	).Return(func(namespace, wfID, runIDArg, signalName string, arg interface{}) error {
		sig := arg.(workflows.LeaseAcquireSignal)
		env.SignalWorkflow(workflows.SignalLeaseGranted, workflows.LeaseGrant{
			RepoPath: "team/svc",
			Epoch:    epoch.Add(1),
			Purpose:  sig.Purpose,
		})
		return nil
	})
	env.OnSignalExternalWorkflow(
		mock.Anything, mock.Anything, mock.Anything, workflows.SignalReleaseLease, mock.Anything,
	).Return(nil)

	env.RegisterDelayedCallback(func() {
		mu.Lock()
		headSHA := pushedHeadSHA
		mu.Unlock()
		if headSHA == "" {
			t.Fatal("expected pushedHeadSHA to be populated before CI/review callback")
		}
		env.SignalWorkflow(workflows.SignalCIResult, workflows.CIResultSignal{
			HeadSHA:   headSHA,
			SourceSHA: headSHA,
			Passed:    true,
		})
		env.SignalWorkflow(workflows.SignalReviewVerdict, workflows.ReviewVerdictSignal{
			Decision: converge.ReviewDecision{
				Verdict:         converge.VerdictApproved,
				ApprovedSHA:     headSHA,
				AuthorActor:     "converge-bot",
				ApproverActor:   "independent-judge",
				MergeConfidence: 5,
			},
		})
	}, 2*time.Second)

	env.ExecuteWorkflow(workflows.RepoTaskWorkflow, workflows.RepoTaskInput{
		Order: converge.WorkOrder{
			RunID:          runID,
			Tier:           converge.AutonomyTier0Automated,
			Priority:       converge.PriorityP1Fleet,
			Team:           "team",
			Driver:         "codemod",
			IntentSummary:  "update greeting",
			BudgetCentsUSD: 100,
			AllowAutoMerge: true,
		},
		RepoPath:         "team/svc",
		EffectiveTier:    converge.AutonomyTier0Automated,
		CodemodOnly:      true,
		Command:          `printf 'after\n' > hello.txt`,
		LeaseWaitTimeout: 10 * time.Second,
		PollInterval:     30 * time.Second,
		VerifyTimeout:    2 * time.Minute,
	})

	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("workflow completed=%v err=%v", env.IsWorkflowCompleted(), env.GetWorkflowError())
	}

	var res workflows.RepoTaskResult
	if err := env.GetWorkflowResult(&res); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	gotPushed := pushedHeadSHA
	gotMerged := mergedWithSHA
	gotBranch := openedMRBranch
	mu.Unlock()

	if res.Outcome != "MERGED" || res.MergedBy != "bot" {
		t.Fatalf("unexpected outcome: %+v", res)
	}
	if res.HeadSHA == "" || res.HeadSHA != gotPushed || gotMerged != res.HeadSHA {
		t.Fatalf("SHA mismatch: res.HeadSHA=%q pushed=%q merged=%q", res.HeadSHA, gotPushed, gotMerged)
	}
	if gotBranch != "converge/"+runID {
		t.Fatalf("expected branch converge/%s, got %q", runID, gotBranch)
	}

	// Verify real Git branch content pushed to bareDir.
	verifyDir := filepath.Join(tmp, "verify")
	mustGit(t, tmp, "clone", "--branch", "converge/"+runID, bareDir, verifyDir)
	content, err := os.ReadFile(filepath.Join(verifyDir, "hello.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "after\n" {
		t.Fatalf("expected updated hello.txt content in bare repo, got %q", string(content))
	}

	// Validate emitted TLA+ control-plane trace.
	events, err := converge.ParseNDJSONTrace(&traceBuf)
	if err != nil {
		t.Fatalf("ParseNDJSONTrace failed: %v", err)
	}
	if err := converge.ValidateControlPlaneTrace(events); err != nil {
		t.Fatalf("ValidateControlPlaneTrace failed: %v", err)
	}

	// Validate hash-chained zero-snippet audit archive.
	auditCount, err := audit.VerifyChain(&auditBuf)
	if err != nil || auditCount != 1 {
		t.Fatalf("expected 1 verified audit record, got count=%d err=%v", auditCount, err)
	}
}
