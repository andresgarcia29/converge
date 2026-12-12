package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestRegistry_MetricsAndHTTP(t *testing.T) {
	reg := NewRegistry()

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reg.IncRunOutcome("MERGED")
			reg.IncAutoMergeDenial(`quote"line\nbreak`)
			reg.IncVCSRequest("gitlab", "200")
			reg.IncEgressRequest("200")
			reg.AddTokens("input", 150)
			reg.AddTokens("cache_read", 120)
		}()
	}
	wg.Wait()

	// Reject non-GET with 405.
	postRec := httptest.NewRecorder()
	reg.ServeHTTP(postRec, httptest.NewRequest(http.MethodPost, "/metrics", nil))
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST /metrics, got %d", postRec.Code)
	}

	getRec := httptest.NewRecorder()
	reg.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if getRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for GET /metrics, got %d", getRec.Code)
	}
	if ct := getRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}

	body := getRec.Body.String()
	for _, want := range []string{
		`converge_runs_total{outcome="MERGED"} 10`,
		`converge_automerge_denials_total{reason="quote\"line\\nbreak"} 10`,
		`converge_vcs_requests_total{provider="gitlab",status="200"} 10`,
		`converge_egress_requests_total{status="200"} 10`,
		`converge_llm_tokens_total{kind="input"} 1500`,
		`converge_llm_tokens_total{kind="cache_read"} 1200`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing line %q in metrics output:\n%s", want, body)
		}
	}
}
