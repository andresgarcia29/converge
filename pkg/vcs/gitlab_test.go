package vcs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/divergedev/converge/pkg/activities"
)

var _ activities.ChangeBodyUpdater = (*GitLabProvider)(nil)
var _ activities.TransientCIRetrier = (*GitLabProvider)(nil)

func TestGitLabProvider_UpdateChangeBody(t *testing.T) {
	var (
		gotMethod string
		gotPath   string
		gotToken  string
		gotBody   map[string]interface{}
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.RawPath
		if gotPath == "" {
			gotPath = r.URL.Path
		}
		gotToken = r.Header.Get("PRIVATE-TOKEN")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	gl, err := NewGitLabProvider(GitLabConfig{
		BaseURL: srv.URL,
		Token:   "gl-tok",
	})
	if err != nil {
		t.Fatalf("NewGitLabProvider failed: %v", err)
	}

	if err := gl.UpdateChangeBody(t.Context(), "team/app", "", "ignored"); err == nil {
		t.Fatal("expected error when changeID is empty")
	}

	wantDesc := "## Intent\n\nFix unit test\n\n## Proven\n\n- [x] `ci` passed"
	if err := gl.UpdateChangeBody(t.Context(), "team/app", "42", wantDesc); err != nil {
		t.Fatalf("UpdateChangeBody failed: %v", err)
	}
	if gotMethod != http.MethodPut {
		t.Fatalf("got method %s, want PUT", gotMethod)
	}
	if gotPath != "/api/v4/projects/team%2Fapp/merge_requests/42" {
		t.Fatalf("got path %q, want %q", gotPath, "/api/v4/projects/team%2Fapp/merge_requests/42")
	}
	if gotToken != "gl-tok" {
		t.Fatalf("got token %q, want gl-tok", gotToken)
	}
	if gotBody["description"] != wantDesc || len(gotBody) != 1 {
		t.Fatalf("unexpected PUT payload: %+v", gotBody)
	}
}

func TestGitLabProvider_RetryTransientCI(t *testing.T) {
	t.Run("retries transient runner and clone failures once", func(t *testing.T) {
		var retried []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/team/app/merge_requests/17":
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"iid": 17,
					"sha": "head-1",
					"head_pipeline": map[string]interface{}{
						"id":     901,
						"status": "failed",
					},
				})
			case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/team/app/pipelines/901/jobs":
				_ = json.NewEncoder(w).Encode([]map[string]interface{}{
					{"id": 10, "name": "node-typecheck", "status": "failed", "failure_reason": "script_failure"},
					{"id": 11, "name": "go-build", "status": "failed", "failure_reason": "runner_system_failure"},
					{"id": 12, "name": "optional", "status": "failed", "allow_failure": true, "failure_reason": "script_failure"},
					{"id": 13, "name": "node-test", "status": "success"},
				})
			case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/team/app/repository/commits/head-1/statuses":
				_ = json.NewEncoder(w).Encode([]map[string]string{
					{"name": "node-typecheck", "status": "failed"},
					{"name": "go-build", "status": "failed"},
				})
			case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/team/app/jobs/10/trace":
				_, _ = w.Write([]byte("buf generate ...\nfatal: reference is not a tree: 83a322ece085a\n"))
			case r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/team/app/jobs/10/retry":
				retried = append(retried, "10")
				_ = json.NewEncoder(w).Encode(map[string]int{"id": 20})
			case r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/team/app/jobs/11/retry":
				retried = append(retried, "11")
				_ = json.NewEncoder(w).Encode(map[string]int{"id": 21})
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		gl, err := NewGitLabProvider(GitLabConfig{BaseURL: srv.URL, Token: "gl-tok"})
		if err != nil {
			t.Fatal(err)
		}
		ok, err := gl.RetryTransientCI(t.Context(), "team/app", "17", "head-1")
		if err != nil || !ok {
			t.Fatalf("expected RetryTransientCI=true, got ok=%v err=%v", ok, err)
		}
		if len(retried) != 2 || retried[0] != "10" || retried[1] != "11" {
			t.Fatalf("expected jobs [10 11] retried, got %v", retried)
		}
	})

	t.Run("skips retry when already retried or external status failed", func(t *testing.T) {
		var retriedCount int
		jobsPayload := []map[string]interface{}{
			{"id": 10, "name": "node-typecheck", "status": "failed", "failure_reason": "runner_system_failure"},
			{"id": 20, "name": "node-typecheck", "status": "failed", "failure_reason": "runner_system_failure"},
		}
		statusesPayload := []map[string]string{
			{"name": "node-typecheck", "status": "failed"},
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/team/app/merge_requests/17":
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"iid": 17,
					"sha": "head-1",
					"head_pipeline": map[string]interface{}{"id": 902, "status": "failed"},
				})
			case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/team/app/pipelines/902/jobs":
				_ = json.NewEncoder(w).Encode(jobsPayload)
			case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/team/app/repository/commits/head-1/statuses":
				_ = json.NewEncoder(w).Encode(statusesPayload)
			case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/team/app/jobs/30/trace":
				_, _ = w.Write([]byte("FAIL pkg/foo_test.go:12: expected 1, got 2\n"))
			case strings.HasSuffix(r.URL.Path, "/retry"):
				retriedCount++
				w.WriteHeader(http.StatusOK)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		gl, err := NewGitLabProvider(GitLabConfig{BaseURL: srv.URL, Token: "gl-tok"})
		if err != nil {
			t.Fatal(err)
		}

		// Already retried once in pipeline -> false.
		ok, err := gl.RetryTransientCI(t.Context(), "team/app", "17", "head-1")
		if err != nil || ok {
			t.Fatalf("expected false for already-retried job, got ok=%v err=%v", ok, err)
		}

		// Real test failure trace -> false.
		jobsPayload = []map[string]interface{}{
			{"id": 30, "name": "go-test", "status": "failed", "failure_reason": "script_failure"},
		}
		ok, err = gl.RetryTransientCI(t.Context(), "team/app", "17", "head-1")
		if err != nil || ok {
			t.Fatalf("expected false for real test failure, got ok=%v err=%v", ok, err)
		}

		// Transient job but external AI review failed -> false.
		jobsPayload = []map[string]interface{}{
			{"id": 31, "name": "go-build", "status": "failed", "failure_reason": "runner_system_failure"},
		}
		statusesPayload = []map[string]string{
			{"name": "temporal/ai-code-review", "status": "failed"},
		}
		ok, err = gl.RetryTransientCI(t.Context(), "team/app", "17", "head-1")
		if err != nil || ok {
			t.Fatalf("expected false when external commit status failed, got ok=%v err=%v", ok, err)
		}
		if retriedCount != 0 {
			t.Fatalf("expected 0 retries, got %d", retriedCount)
		}
	})
}
