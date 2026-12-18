package planner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/divergedev/converge/pkg/converge"
	"github.com/divergedev/converge/pkg/ingest"
	"github.com/divergedev/converge/pkg/residency"
)

type stubBudgetMgr struct {
	created []string
}

func (b *stubBudgetMgr) CreateTaskBudget(_ context.Context, runID string, _ int) error {
	b.created = append(b.created, runID)
	return nil
}

func (b *stubBudgetMgr) DeleteTaskBudget(_ context.Context, _ string) error { return nil }

func TestHeuristicPlanner_DeterminismTierEscalationAndClarifications(t *testing.T) {
	p := NewHeuristicPlanner()
	res, err := p.PlanTurn(context.Background(), PlanRequest{
		MissionID:     "m-1",
		Title:         "Migrate TLS ciphers",
		Lane:          "HIGH_ASSURANCE",
		RequestedTier: converge.AutonomyTier1Scoped,
		DataRegion:    "us-central1",
		Team:          "platform",
		TargetRepos:   []string{"github.com/org/a", "github.com/org/b"},
		Messages:      []PlanMessage{{Role: "human", BodyMarkdown: "Drop TLS 1.0 across services"}},
		Sources: []ingest.SourceSnapshot{
			{ID: "src-1", ContentSHA256: "abc", Title: "Security RFC"},
		},
	})
	if err != nil {
		t.Fatalf("PlanTurn failed: %v", err)
	}
	if res.Plan.EffectiveTier != converge.AutonomyTier3HighAssurance {
		t.Fatalf("expected upward escalation to Tier 3 for HIGH_ASSURANCE, got %d", res.Plan.EffectiveTier)
	}
	if !res.Plan.RequiresHumanPlanAck {
		t.Fatal("expected RequiresHumanPlanAck=true")
	}
	if len(res.Plan.Steps) != 2 || len(res.Plan.Steps[1].DependsOn) != 1 || res.Plan.Steps[1].DependsOn[0] != "step-1" {
		t.Fatalf("expected chained DAG steps, got %+v", res.Plan.Steps)
	}
	if len(res.Clarifications) != 1 {
		t.Fatalf("expected initial clarification card, got %+v", res.Clarifications)
	}
	if res.DraftSpec.SpecSHA256 == "" {
		t.Fatal("expected non-empty SpecSHA256")
	}
}

func TestHTTPPlanner_ResidencyBudgetFramingAndJSONParse(t *testing.T) {
	// Global endpoint must be rejected fail-closed in sovereign_cell mode.
	cellCfg := &residency.Config{
		Mode:                residency.ModeSovereignCell,
		CellRegion:          "eu",
		AllowedCloudRegions: []string{"europe-west4"},
		Repos:               residency.ReposResidencyConfig{AllowedDataRegions: []string{"eu"}},
		Connectors: residency.ConnectorsResidencyConfig{
			LLMEgress: residency.LLMEgressPolicy{
				AllowedEndpoints:     []string{"https://llm.eu.internal"},
				ForbidGlobalLocation: true,
			},
		},
	}
	if _, err := NewHTTPPlanner(HTTPPlannerConfig{
		Endpoint:  "https://aiplatform.googleapis.com/v1/projects/p/locations/global",
		Residency: cellCfg,
	}); err == nil {
		t.Fatal("expected NewHTTPPlanner to reject locations/global endpoint")
	}

	var seenBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		seenBody = string(raw)
		planResp := PlanResponse{
			ReplyMarkdown: "Proposed 1-step plan",
			DraftSpec: SpecDraft{
				ProblemStatement: "Fix bug",
				TargetRepos:      []string{"github.com/org/eu-svc"},
			},
			Plan: ExecutionPlan{
				EffectiveTier: converge.AutonomyTier0Automated, // Should be clamped up to RequestedTier!
				Steps:         []ExecutionStep{{StepID: "step-1", RepoPath: "github.com/org/eu-svc"}},
			},
		}
		planJSON, _ := json.Marshal(planResp)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": string(planJSON)}},
			},
		})
	}))
	defer srv.Close()

	cellSrvCfg := &residency.Config{
		Mode:                residency.ModeSovereignCell,
		CellRegion:          "eu",
		AllowedCloudRegions: []string{"europe-west4"},
		Repos:               residency.ReposResidencyConfig{AllowedDataRegions: []string{"eu"}},
		Connectors: residency.ConnectorsResidencyConfig{
			LLMEgress: residency.LLMEgressPolicy{
				AllowedEndpoints:     []string{srv.URL},
				ForbidGlobalLocation: true,
			},
		},
	}
	budget := &stubBudgetMgr{}
	hp, err := NewHTTPPlanner(HTTPPlannerConfig{
		Endpoint:          srv.URL,
		APIKey:            "secret",
		Residency:         cellSrvCfg,
		Budget:            budget,
		SpendPerTurnCents: 20,
	})
	if err != nil {
		t.Fatalf("NewHTTPPlanner: %v", err)
	}

	out, err := hp.PlanTurn(context.Background(), PlanRequest{
		MissionID:     "m-eu-1",
		Title:         "EU refactor",
		Lane:          "SPEC",
		RequestedTier: converge.AutonomyTier2MultiRepo,
		DataRegion:    "eu",
		Team:          "platform",
		BudgetCents:   25,
		Sources: []ingest.SourceSnapshot{
			{ID: "src-1", ContentSHA256: "h1", RawFramedText: "raw issue text"},
		},
	})
	if err != nil {
		t.Fatalf("PlanTurn: %v", err)
	}
	if out.Plan.EffectiveTier != converge.AutonomyTier2MultiRepo {
		t.Fatalf("expected upward-clamped tier 2, got %d", out.Plan.EffectiveTier)
	}
	if !strings.Contains(seenBody, "untrusted_external_context") {
		t.Fatalf("expected framed untrusted context in LLM request: %s", seenBody)
	}
	if len(budget.created) != 1 || budget.created[0] != "mission-plan-m-eu-1" {
		t.Fatalf("expected mission budget reservation, got %+v", budget.created)
	}

	// Second turn exceeds 25 cents budget (20 + 20 > 25) and fails closed.
	if _, err := hp.PlanTurn(context.Background(), PlanRequest{
		MissionID:   "m-eu-1",
		DataRegion:  "eu",
		BudgetCents: 25,
	}); err == nil || !strings.Contains(err.Error(), "budget exhausted") {
		t.Fatalf("expected budget exhaustion error, got %v", err)
	}
}

func TestHTTPPlanner_IntraRegion429FallbackAndScopedCacheKey(t *testing.T) {
	var seenRegions []string
	var seenCacheKeys []string
	var seenDataRegions []string
	failAll429 := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reg := r.Header.Get("X-Converge-LLM-Region")
		seenRegions = append(seenRegions, reg)
		seenCacheKeys = append(seenCacheKeys, r.Header.Get("X-Converge-Cache-Key"))
		seenDataRegions = append(seenDataRegions, r.Header.Get("X-Converge-Data-Region"))

		if failAll429 || reg == "europe-west4" || reg == "europe-west1" {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("rate limited"))
			return
		}
		planResp := PlanResponse{
			ReplyMarkdown: "Fallback succeeded in " + reg,
			DraftSpec:     SpecDraft{ProblemStatement: "EU mission"},
			Plan:          ExecutionPlan{EffectiveTier: converge.AutonomyTier1Scoped},
		}
		planJSON, _ := json.Marshal(planResp)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": string(planJSON)}}},
		})
	}))
	defer srv.Close()

	euCell := &residency.Config{
		Mode:                residency.ModeSovereignCell,
		CellRegion:          "eu",
		AllowedCloudRegions: []string{"europe-west4", "europe-west1", "europe-west3"},
		Repos:               residency.ReposResidencyConfig{AllowedDataRegions: []string{"eu"}},
		Connectors: residency.ConnectorsResidencyConfig{
			LLMEgress: residency.LLMEgressPolicy{
				AllowedEndpoints:       []string{srv.URL},
				AllowedFallbackRegions: []string{"europe-west4", "europe-west1", "europe-west3"},
				ForbidGlobalLocation:   true,
				CacheKeyScope:          "region_tenant_mission",
			},
		},
	}

	hp, err := NewHTTPPlanner(HTTPPlannerConfig{
		Endpoint:  srv.URL,
		Residency: euCell,
	})
	if err != nil {
		t.Fatalf("NewHTTPPlanner: %v", err)
	}

	out, err := hp.PlanTurn(context.Background(), PlanRequest{
		MissionID:  "m-eu-fb",
		DataRegion: "eu",
		TenantID:   "tenant-eu-1",
		Team:       "platform",
	})
	if err != nil {
		t.Fatalf("PlanTurn fallback failed: %v", err)
	}
	if out.ReplyMarkdown != "Fallback succeeded in europe-west3" {
		t.Fatalf("unexpected reply: %q", out.ReplyMarkdown)
	}
	wantOrder := []string{"europe-west4", "europe-west1", "europe-west3"}
	if strings.Join(seenRegions, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("expected intra-region fallback order %v, got %v", wantOrder, seenRegions)
	}
	if seenDataRegions[0] != "eu" || seenCacheKeys[0] == "" {
		t.Fatalf("expected X-Converge-Data-Region=eu and X-Converge-Cache-Key, got region=%q key=%q", seenDataRegions[0], seenCacheKeys[0])
	}

	// Verify distinct cache key for different tenant on same mission/region.
	if _, err := hp.PlanTurn(context.Background(), PlanRequest{
		MissionID:  "m-eu-fb",
		DataRegion: "eu",
		TenantID:   "tenant-eu-2",
		Team:       "platform",
	}); err != nil {
		t.Fatalf("second tenant PlanTurn failed: %v", err)
	}
	lastKey := seenCacheKeys[len(seenCacheKeys)-1]
	if lastKey == "" || lastKey == seenCacheKeys[0] {
		t.Fatalf("expected tenant-scoped cache keys to differ, got %q vs %q", seenCacheKeys[0], lastKey)
	}

	// When all EU fallback regions return 429, fail closed with ErrLLMRegionExhausted.
	failAll429 = true
	if _, err := hp.PlanTurn(context.Background(), PlanRequest{
		MissionID:  "m-eu-fb",
		DataRegion: "eu",
		TenantID:   "tenant-eu-1",
	}); !errors.Is(err, ErrLLMRegionExhausted) {
		t.Fatalf("expected ErrLLMRegionExhausted, got %v", err)
	}
}

type stubPlannerBudget struct {
	creates int
}

func (b *stubPlannerBudget) CreateTaskBudget(_ context.Context, _ string, _ int) error {
	b.creates++
	return nil
}

func (b *stubPlannerBudget) DeleteTaskBudget(_ context.Context, _ string) error {
	return nil
}

func TestHTTPPlannerSecurityHardening_RollbackBudgetRedirectAndCaseInsensitiveEndpoints(t *testing.T) {
	// 1. Spend rollback on 500 error & single CreateTaskBudget call on subsequent turns; redirect rejected; case-insensitive RegionalEndpoints.
	var return500 bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "http://169.254.169.254/secret", http.StatusFound)
			return
		}
		if return500 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		planJSON, _ := json.Marshal(PlanResponse{
			ReplyMarkdown: "Recovered",
			DraftSpec:     SpecDraft{ProblemStatement: "Fix"},
			Plan:          ExecutionPlan{EffectiveTier: converge.AutonomyTier1Scoped},
		})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": string(planJSON)}}},
		})
	}))
	defer srv.Close()

	// Reject redirects fail closed.
	redirPlanner, err := NewHTTPPlanner(HTTPPlannerConfig{Endpoint: srv.URL + "/redirect"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := redirPlanner.PlanTurn(context.Background(), PlanRequest{MissionID: "m-redir"}); err == nil {
		t.Fatal("expected HTTP 302 redirect to fail closed in HTTPPlanner")
	}

	budget := &stubPlannerBudget{}
	hp, err := NewHTTPPlanner(HTTPPlannerConfig{
		Endpoint: srv.URL,
		RegionalEndpoints: map[string]string{
			"EUROPE-WEST4": srv.URL,
		},
		Residency: &residency.Config{
			Mode:                residency.ModeSovereignCell,
			CellRegion:          "eu",
			AllowedCloudRegions: []string{"europe-west4"},
			Connectors: residency.ConnectorsResidencyConfig{
				LLMEgress: residency.LLMEgressPolicy{
					AllowedEndpoints:       []string{srv.URL},
					AllowedFallbackRegions: []string{"europe-west4"},
					ForbidGlobalLocation:   true,
					CacheKeyScope:          "region_tenant_mission",
				},
			},
		},
		Budget:            budget,
		SpendPerTurnCents: 60,
	})
	if err != nil {
		t.Fatalf("NewHTTPPlanner: %v", err)
	}

	// Failing turn rolls back spend so budget=100 allows two subsequent 60-cent? Wait: 60+60 > 100, so first turn rolls back leaving 0 spent, next turn succeeds!
	return500 = true
	if _, err := hp.PlanTurn(context.Background(), PlanRequest{
		MissionID:   "m-rollback",
		BudgetCents: 100,
	}); err == nil {
		t.Fatal("expected 500 error")
	}
	return500 = false
	if _, err := hp.PlanTurn(context.Background(), PlanRequest{
		MissionID:   "m-rollback",
		BudgetCents: 100,
	}); err != nil {
		t.Fatalf("expected subsequent turn to succeed after spend rollback, got %v", err)
	}
	if budget.creates != 1 {
		t.Fatalf("expected CreateTaskBudget called once per mission, got %d", budget.creates)
	}
}
