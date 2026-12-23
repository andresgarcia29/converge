package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"

	convergev1 "github.com/divergedev/converge/gen/converge/v1"
	"github.com/divergedev/converge/pkg/auth"
)

type stubModelLister struct {
	models []ModelOption
	err    error
}

func (l stubModelLister) ListModels(context.Context) ([]ModelOption, error) { return l.models, l.err }

func optionsRequest[T any](msg *T) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set("Authorization", "Bearer tok")
	return req
}

func TestGetWorkOrderOptions(t *testing.T) {
	srv := NewServer(Config{
		AuthToken:             "tok",
		DefaultModel:          "Flash (Low)",
		DefaultBudgetCentsUSD: 1500,
		ModelLister: stubModelLister{models: []ModelOption{
			{ID: "flash", Label: "Flash", Provider: "google", Driver: "agy", Efforts: []ModelEffort{{"Low", "Flash (Low)"}, {"High", "Flash (High)"}}},
			{ID: "unusable", Label: "No effort the driver accepts"},
		}},
	})

	resp, err := srv.GetWorkOrderOptions(t.Context(), optionsRequest(&convergev1.GetWorkOrderOptionsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	got := resp.Msg
	if got.GetDefaultModel() != "Flash (Low)" || got.GetDefaultBudgetCentsUsd() != 1500 {
		t.Errorf("defaults = %q, %d", got.GetDefaultModel(), got.GetDefaultBudgetCentsUsd())
	}
	if len(got.GetModels()) != 1 || got.GetModels()[0].GetId() != "flash" || got.GetModels()[0].GetDriver() != "agy" || got.GetModels()[0].GetEfforts()[1].GetModel() != "Flash (High)" {
		t.Errorf("models = %v", got.GetModels())
	}

	if _, err := srv.GetWorkOrderOptions(t.Context(), connect.NewRequest(&convergev1.GetWorkOrderOptionsRequest{})); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("anonymous caller: err = %v", err)
	}
}

func TestGetWorkOrderOptions_ListerFailure(t *testing.T) {
	srv := NewServer(Config{AuthToken: "tok", ModelLister: stubModelLister{err: errors.New("catalog down")}})
	_, err := srv.GetWorkOrderOptions(t.Context(), optionsRequest(&convergev1.GetWorkOrderOptionsRequest{}))
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("err = %v", err)
	}
}

func TestSubmitWorkOrder_DefaultBudget(t *testing.T) {
	for _, tc := range []struct {
		name       string
		defaultCap int
		budget     int32
		codemod    bool
		want       int
	}{
		{"missing budget takes the default", 1500, 0, false, 1500},
		{"explicit budget wins", 1500, 200, false, 200},
		{"codemod spends nothing", 1500, 0, true, 0},
		{"no default configured", 0, 0, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := &spyController{}
			srv := NewServer(Config{AuthToken: "tok", Controller: ctrl, DefaultBudgetCentsUSD: tc.defaultCap})
			order := &convergev1.WorkOrder{RunId: "r1", BudgetCentsUsd: tc.budget}
			for _, req := range []*convergev1.SubmitWorkOrderRequest{
				{Spec: &convergev1.SubmitWorkOrderRequest_Task{Task: &convergev1.RepoTaskSpec{Order: order, RepoPath: "acme/a", CodemodOnly: tc.codemod}}},
				{Spec: &convergev1.SubmitWorkOrderRequest_Fleet{Fleet: &convergev1.FleetRolloutSpec{Order: order, CodemodOnly: tc.codemod}}},
				{Spec: &convergev1.SubmitWorkOrderRequest_Factory{Factory: &convergev1.FactoryRunSpec{Order: order, CodemodOnly: tc.codemod}}},
			} {
				if _, err := srv.SubmitWorkOrder(t.Context(), optionsRequest(req)); err != nil {
					t.Fatal(err)
				}
			}
			if got := ctrl.lastTask.Order.BudgetCentsUSD; got != tc.want {
				t.Errorf("task budget = %d, want %d", got, tc.want)
			}
			if got := ctrl.lastFleet.Order.BudgetCentsUSD; got != tc.want {
				t.Errorf("fleet budget = %d, want %d", got, tc.want)
			}
			if got := ctrl.lastFactory.Order.BudgetCentsUSD; got != tc.want {
				t.Errorf("factory budget = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestLegacyWorkOrder_DefaultBudget(t *testing.T) {
	ctrl := &spyController{}
	srv := NewServer(Config{AuthToken: "tok", Controller: ctrl, DefaultBudgetCentsUSD: 1500})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workorders", strings.NewReader(`{"kind":"task","task":{"repoPath":"acme/a","order":{"runId":"r1"}}}`))
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	srv.LegacyWorkOrderHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted || ctrl.lastTask == nil || ctrl.lastTask.Order.BudgetCentsUSD != 1500 {
		t.Fatalf("status = %d, task = %+v", rec.Code, ctrl.lastTask)
	}
}

type recordingAuthorizer struct {
	auth.Authorizer
	budgets []int
}

func (a *recordingAuthorizer) Authorize(ctx context.Context, req auth.AuthzRequest) (auth.Decision, error) {
	a.budgets = append(a.budgets, req.BudgetCentsUSD)
	return a.Authorizer.Authorize(ctx, req)
}

func TestSubmitWorkOrder_DefaultBudgetIsAuthorized(t *testing.T) {
	engine, err := auth.NewPolicyEngine(auth.DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	authz := &recordingAuthorizer{Authorizer: engine}
	srv := NewServer(Config{AuthToken: "tok", Controller: &spyController{}, Authorizer: authz, DefaultBudgetCentsUSD: 1500})
	_, err = srv.SubmitWorkOrder(t.Context(), optionsRequest(&convergev1.SubmitWorkOrderRequest{
		Spec: &convergev1.SubmitWorkOrderRequest_Task{Task: &convergev1.RepoTaskSpec{RepoPath: "acme/a", Order: &convergev1.WorkOrder{RunId: "r1"}}},
	}))
	if len(authz.budgets) == 0 || authz.budgets[0] != 1500 {
		t.Fatalf("authorized budgets = %v (err = %v), want the default", authz.budgets, err)
	}
}
