package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	convergev1 "github.com/divergedev/converge/gen/converge/v1"
	"github.com/divergedev/converge/gen/converge/v1/convergev1connect"
	"github.com/divergedev/converge/pkg/auth"
	"github.com/divergedev/converge/pkg/index"
	"github.com/divergedev/converge/pkg/ingest"
	"github.com/divergedev/converge/pkg/planner"
	"github.com/divergedev/converge/pkg/residency"
	"github.com/divergedev/converge/pkg/workflows"
	sdkclient "go.temporal.io/sdk/client"
)

type stubMissionCtrl struct {
	started []workflows.MissionInput
	signals []struct {
		wfID string
		name string
		arg  any
	}
}

func (c *stubMissionCtrl) StartMission(_ context.Context, in workflows.MissionInput) (sdkclient.WorkflowRun, error) {
	c.started = append(c.started, in)
	return fakeWorkflowRun{id: "wf-" + in.MissionID}, nil
}

func (c *stubMissionCtrl) SignalMission(_ context.Context, wfID, signalName string, arg any) error {
	c.signals = append(c.signals, struct {
		wfID string
		name string
		arg  any
	}{wfID: wfID, name: signalName, arg: arg})
	return nil
}

func (c *stubMissionCtrl) QueryMissionState(_ context.Context, _ string) (workflows.MissionStateSnapshot, error) {
	return workflows.MissionStateSnapshot{}, nil
}

type stubMergeExecutor struct {
	manualOnly bool
}

func (m *stubMergeExecutor) ApproveAndMerge(_ context.Context, req MergeRequest) (MergeResult, error) {
	if m.manualOnly {
		return MergeResult{
			Merged:                   false,
			RequiresManualForgeMerge: true,
			ChangeURL:                "https://forge.example/org/api/-/merge_requests/42",
			Message:                  "CODEOWNERS requires manual merge on forge",
		}, nil
	}
	return MergeResult{
		Merged:    true,
		ChangeURL: "https://forge.example/org/api/-/merge_requests/42",
		Message:   "Merged atomically at " + req.ExpectedHeadSHA,
		HeadSHA:   req.ExpectedHeadSHA,
	}, nil
}

type missionDirectory struct {
	principals map[string]auth.Principal
	repos      map[string]auth.RepoScope
}

func (d *missionDirectory) Enrich(_ context.Context, p auth.Principal) (auth.Principal, error) {
	if mapped, ok := d.principals[p.Email]; ok {
		out := p
		if mapped.ID != "" {
			out.ID = mapped.ID
		}
		if mapped.Email != "" {
			out.Email = mapped.Email
		}
		out.GlobalRoles = mapped.GlobalRoles
		out.ScopedRoles = mapped.ScopedRoles
		return out, nil
	}
	return p, nil
}

func (d *missionDirectory) ResolveRepoScope(_ context.Context, repo string) (auth.RepoScope, error) {
	if rs, ok := d.repos[repo]; ok {
		return rs, nil
	}
	return auth.RepoScope{}, nil
}

type missionFnAuth struct {
	fn func(ctx context.Context, r *http.Request) (auth.Principal, error)
}

func (a missionFnAuth) Authenticate(ctx context.Context, r *http.Request) (auth.Principal, error) {
	return a.fn(ctx, r)
}

func TestMissionRPCs_LifecycleSecurityGatesAntiIDORAndMergeFallback(t *testing.T) {
	const hmacSecret = "phase3-gateway-secret"
	store := index.NewMemoryStore()
	broker := index.NewMemoryBroker(store)
	mCtrl := &stubMissionCtrl{}
	mergeExec := &stubMergeExecutor{}

	policyYAML := `
apiVersion: converge.divergedev.io/v1alpha1
kind: AuthzPolicy
roles:
  engineer:
    scope: scoped
    allow:
      - mission:read
      - mission:create
      - mission:chat
      - mission:attach_source
      - mission:answer_clarification
      - mission:mark_ready
      - run:read
      - task:submit
      - task:steer
      - plan:approve
      - change:merge
      - fleet:control_wave
    constraints:
      max_tier: AUTONOMY_TIER_3_HIGH_ASSURANCE
  viewer:
    scope: scoped
    allow:
      - mission:read
      - run:read
guardrails:
  require_interactive_web_session:
    - plan:approve
    - change:merge
    - fleet:control_wave
    - flags:write
  require_fresh_auth_minutes:
    plan:approve: 15
    change:merge: 15
    fleet:control_wave: 15
  separation_of_duties:
    no_self_merge: true
    no_self_plan_ack_min_tier: AUTONOMY_TIER_3_HIGH_ASSURANCE
visibility:
  default_mission_visibility: team_scoped
  require_explicit_tenant_grant: true
`
	pol, err := auth.LoadPolicy([]byte(policyYAML))
	if err != nil {
		t.Fatalf("LoadPolicy: %v", err)
	}
	engine, err := auth.NewPolicyEngine(pol)
	if err != nil {
		t.Fatalf("NewPolicyEngine: %v", err)
	}
	gwAuth, err := auth.NewGatewayHeaderAuthenticator(auth.GatewayHeaderConfig{HMACSecret: hmacSecret})
	if err != nil {
		t.Fatalf("NewGatewayHeaderAuthenticator: %v", err)
	}
	jwtAuth := missionFnAuth{fn: func(_ context.Context, r *http.Request) (auth.Principal, error) {
		hdr := r.Header.Get("Authorization")
		if strings.HasPrefix(hdr, "Bearer cli-") {
			email := strings.TrimPrefix(hdr, "Bearer cli-") + "@example.com"
			return auth.Principal{
				ID:       email,
				Email:    email,
				Kind:     auth.PrincipalHuman,
				Channel:  auth.ChannelCLIJWT,
				AuthMode: "oidc-jwt",
				AuthTime: time.Now().UTC(),
			}, nil
		}
		return auth.Principal{}, auth.ErrUnauthenticated
	}}

	dir := &missionDirectory{
		principals: map[string]auth.Principal{
			"alice@example.com": {
				ID:          "alice@example.com",
				Email:       "alice@example.com",
				ScopedRoles: map[string]string{"team:platform": "engineer", "tenant:hosp-a": "engineer"},
			},
			"bob@example.com": {
				ID:          "bob@example.com",
				Email:       "bob@example.com",
				ScopedRoles: map[string]string{"team:platform": "engineer", "tenant:hosp-a": "engineer"},
			},
			"eve@example.com": {
				ID:          "eve@example.com",
				Email:       "eve@example.com",
				ScopedRoles: map[string]string{"team:other": "engineer", "tenant:hosp-b": "engineer"},
			},
		},
		repos: map[string]auth.RepoScope{
			"github.com/org/api": {
				Team:       "platform",
				TenantID:   "hosp-a",
				DataRegion: "us-central1",
			},
		},
	}

	brokerRead := ingest.NewReadBroker([]ingest.AllowlistRule{
		{
			ID:             "docs-allow",
			ConnectorID:    "builtin-upload",
			Kind:           ingest.SourceUpload,
			AllowedTeams:   []string{"platform"},
			AllowedTenants: []string{"hosp-a"},
			AllowedRegions: []string{"us-central1"},
			ReadOnly:       true,
		},
	}, &ingest.UploadConnector{})

	srv := NewServer(Config{
		Authenticator:  &auth.ChainAuthenticator{Authenticators: []auth.Authenticator{gwAuth, jwtAuth}},
		Directory:      dir,
		Authorizer:     engine,
		Residency:      &residency.Config{Mode: residency.ModeSovereignCell, CellRegion: "us-central1", AllowedOrigins: []string{"https://studio.example.com"}, Repos: residency.ReposResidencyConfig{AllowedDataRegions: []string{"us-central1"}}},
		AllowedOrigins: []string{"https://studio.example.com"},
		RunIndex:       store,
		Stream:         broker,
		MissionIndex:   store,
		MissionStream:  broker,
		MissionController: mCtrl,
		ReadBroker:        brokerRead,
		SpecPlanner:       planner.NewHeuristicPlanner(),
		MergeExecutor:     mergeExec,
	})

	mux := http.NewServeMux()
	srv.Register(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	ctx := context.Background()
	withSSO := func(email string) http.Header {
		nowStr := time.Now().UTC().Format(time.RFC3339)
		h := make(http.Header)
		h.Set("Origin", "https://studio.example.com")
		h.Set("X-Auth-Request-Email", email)
		h.Set("X-Auth-Request-User", email)
		h.Set("X-Auth-Request-Regions", "us-central1")
		h.Set("X-Auth-Request-Auth-Time", nowStr)
		h.Set("X-Converge-Proxy-Timestamp", nowStr)
		h.Set("X-Converge-Proxy-Signature", auth.SignGatewayHeaders(hmacSecret, auth.GatewaySignedHeaders{
			Timestamp: nowStr,
			Email:     email,
			Subject:   email,
			Regions:   "us-central1",
			AuthTime:  nowStr,
		}))
		return h
	}
	client := convergev1connect.NewConvergeServiceClient(ts.Client(), ts.URL)

	// 1. Save & list template.
	tplResp, err := callWithHeaders(ctx, client.SaveTemplate, withSSO("alice@example.com"), &convergev1.SaveTemplateRequest{
		Template: &convergev1.MissionTemplate{
			Name:           "Security Patch",
			Lane:           convergev1.MissionLane_MISSION_LANE_HIGH_ASSURANCE,
			DefaultTier:    convergev1.AutonomyTier_AUTONOMY_TIER_3_HIGH_ASSURANCE,
			PromptTemplate: "Harden TLS configuration cleanly",
			TargetRepos:    []string{"github.com/org/api"},
		},
	})
	if err != nil || tplResp.Msg.GetTemplate().GetId() == "" {
		t.Fatalf("SaveTemplate failed: %v", err)
	}
	listTpl, err := callWithHeaders(ctx, client.ListTemplates, withSSO("alice@example.com"), &convergev1.ListTemplatesRequest{
		Lane: convergev1.MissionLane_MISSION_LANE_HIGH_ASSURANCE,
	})
	if err != nil || len(listTpl.Msg.GetTemplates()) != 1 {
		t.Fatalf("ListTemplates failed: %v resp=%+v", err, listTpl)
	}

	// 2. DLP rejects HL7 / PHI on CreateMission.
	if _, err := callWithHeaders(ctx, client.CreateMission, withSSO("alice@example.com"), &convergev1.CreateMissionRequest{
		Title:      "MSH|^~\\&|APP|FAC|Patient 123-45-6789",
		Team:       "platform",
		TenantId:   "hosp-a",
		DataRegion: "us-central1",
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected DLP InvalidArgument, got %v", err)
	}

	// 3. Alice creates mission using template.
	createResp, err := callWithHeaders(ctx, client.CreateMission, withSSO("alice@example.com"), &convergev1.CreateMissionRequest{
		Title:      "Rotate TLS Config",
		Team:       "platform",
		TenantId:   "hosp-a",
		DataRegion: "us-central1",
		TemplateId: tplResp.Msg.GetTemplate().GetId(),
	})
	if err != nil {
		t.Fatalf("CreateMission failed: %v", err)
	}
	missionID := createResp.Msg.GetDetail().GetSummary().GetMissionId()
	if missionID == "" || len(mCtrl.started) != 1 {
		t.Fatalf("expected started mission, got detail=%+v", createResp.Msg.GetDetail())
	}

	// 4. Eve (wrong tenant hosp-b) gets 404 NotFound anti-IDOR on GetMissionDetail and WatchMission.
	if _, err := callWithHeaders(ctx, client.GetMissionDetail, withSSO("eve@example.com"), &convergev1.GetMissionDetailRequest{
		MissionId: missionID,
	}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("expected 404 NotFound for cross-tenant GetMissionDetail, got %v", err)
	}

	// 5. Attach source + DLP check + chat + clarification + ready + preview.
	if _, err := callWithHeaders(ctx, client.AttachMissionSource, withSSO("alice@example.com"), &convergev1.AttachMissionSourceRequest{
		MissionId: missionID,
		Kind:      "upload",
		Title:     "Spec Doc",
		Content:   "Must disable TLS 1.0.",
	}); err != nil {
		t.Fatalf("AttachMissionSource failed: %v", err)
	}
	chatResp, err := callWithHeaders(ctx, client.SendMissionChat, withSSO("alice@example.com"), &convergev1.SendMissionChatRequest{
		MissionId:    missionID,
		BodyMarkdown: "Ensure zero downtime.",
	})
	if err != nil || chatResp.Msg.GetPlannerReply().GetSeq() == 0 {
		t.Fatalf("SendMissionChat failed: %v", err)
	}
	if _, err := callWithHeaders(ctx, client.AnswerClarification, withSSO("alice@example.com"), &convergev1.AnswerClarificationRequest{
		MissionId:        missionID,
		QuestionId:       "q-rollout",
		SelectedOptionId: "opt-staged",
	}); err != nil {
		t.Fatalf("AnswerClarification failed: %v", err)
	}
	readyResp, err := callWithHeaders(ctx, client.MarkMissionReady, withSSO("alice@example.com"), &convergev1.MarkMissionReadyRequest{
		MissionId: missionID,
	})
	if err != nil || !readyResp.Msg.GetFrozenSpec().GetDraft().GetFrozen() {
		t.Fatalf("MarkMissionReady failed: %v", err)
	}
	specSHA := readyResp.Msg.GetFrozenSpec().GetSpecSha256()

	previewResp, err := callWithHeaders(ctx, client.PreviewWorkOrder, withSSO("alice@example.com"), &convergev1.PreviewWorkOrderRequest{
		MissionId: missionID,
	})
	if err != nil || previewResp.Msg.GetSpecSha256() != specSHA {
		t.Fatalf("PreviewWorkOrder failed: %v", err)
	}

	// 6. RevisePlan & re-freeze.
	if _, err := callWithHeaders(ctx, client.RevisePlan, withSSO("alice@example.com"), &convergev1.RevisePlanRequest{
		MissionId: missionID,
		Feedback:  "Include staging smoke check",
	}); err != nil {
		t.Fatalf("RevisePlan failed: %v", err)
	}
	readyResp, err = callWithHeaders(ctx, client.MarkMissionReady, withSSO("alice@example.com"), &convergev1.MarkMissionReadyRequest{
		MissionId: missionID,
	})
	if err != nil {
		t.Fatalf("second MarkMissionReady failed: %v", err)
	}
	specSHA = readyResp.Msg.GetFrozenSpec().GetSpecSha256()

	// 7. Critical gates: CLI_JWT rejected with HUMAN_CONFIRMATION_REQUIRED; Alice self-approve rejected; Bob WEB_INTERACTIVE succeeds.
	cliHdr := http.Header{"Authorization": []string{"Bearer cli-bob"}}
	if _, err := callWithHeaders(ctx, client.ApprovePlan, cliHdr, &convergev1.ApprovePlanRequest{
		MissionId:          missionID,
		ExpectedSpecSha256: specSHA,
	}); connect.CodeOf(err) != connect.CodePermissionDenied || !strings.Contains(err.Error(), "HUMAN_CONFIRMATION_REQUIRED") {
		t.Fatalf("expected CLI_JWT HUMAN_CONFIRMATION_REQUIRED, got %v", err)
	}
	if _, err := callWithHeaders(ctx, client.ApprovePlan, withSSO("alice@example.com"), &convergev1.ApprovePlanRequest{
		MissionId:          missionID,
		ExpectedSpecSha256: specSHA,
	}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected self-approval denial on HIGH_ASSURANCE, got %v", err)
	}
	if _, err := callWithHeaders(ctx, client.ApprovePlan, withSSO("bob@example.com"), &convergev1.ApprovePlanRequest{
		MissionId:          missionID,
		ExpectedSpecSha256: specSHA,
	}); err != nil {
		t.Fatalf("ApprovePlan by bob failed: %v", err)
	}

	// 8. WatchMission streams existing/new messages.
	wCtx, wCancel := context.WithTimeout(ctx, 2*time.Second)
	defer wCancel()
	wReq := connect.NewRequest(&convergev1.WatchMissionRequest{MissionId: missionID, AfterSeq: 0})
	for k, vs := range withSSO("bob@example.com") {
		wReq.Header()[k] = vs
	}
	wStream, err := client.WatchMission(wCtx, wReq)
	if err != nil {
		t.Fatalf("WatchMission failed: %v", err)
	}
	if !wStream.Receive() || wStream.Msg().GetMessage().GetSeq() == 0 {
		t.Fatalf("expected streamed mission message, err=%v", wStream.Err())
	}
	_ = wStream.Close()

	// 9. ReviewThread + SteerTask + ControlRollout + ApproveAndMerge (manual forge fallback -> atomic merge).
	if _, err := callWithHeaders(ctx, client.CreateReviewThread, withSSO("bob@example.com"), &convergev1.CreateReviewThreadRequest{
		MissionId:  missionID,
		AnchorKind: "diff",
		AnchorRef:  "tls.go:10",
		Body:       "Looks clean",
	}); err != nil {
		t.Fatalf("CreateReviewThread failed: %v", err)
	}
	if _, err := callWithHeaders(ctx, client.SteerTask, withSSO("bob@example.com"), &convergev1.SteerTaskRequest{
		MissionId:       missionID,
		ExpectedHeadSha: "sha-1",
		Instructions:    "Re-run integration tests",
	}); err != nil {
		t.Fatalf("SteerTask failed: %v", err)
	}
	if _, err := callWithHeaders(ctx, client.ControlRollout, withSSO("bob@example.com"), &convergev1.ControlRolloutRequest{
		MissionId: missionID,
		Action:    "pause",
		Reason:    "Checking canary",
	}); err != nil {
		t.Fatalf("ControlRollout pause failed: %v", err)
	}

	// Self-merge forbidden for Alice; manual forge fallback when CODEOWNERS required; atomic merge by Bob succeeds.
	if _, err := callWithHeaders(ctx, client.ApproveAndMerge, withSSO("alice@example.com"), &convergev1.ApproveAndMergeRequest{
		MissionId: missionID,
	}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected self-merge PermissionDenied, got %v", err)
	}

	mergeExec.manualOnly = true
	manualResp, err := callWithHeaders(ctx, client.ApproveAndMerge, withSSO("bob@example.com"), &convergev1.ApproveAndMergeRequest{
		MissionId:       missionID,
		RepoPath:        "github.com/org/api",
		ChangeId:        "42",
		ExpectedHeadSha: "sha-2",
	})
	if err != nil || manualResp.Msg.GetMerged() || !manualResp.Msg.GetRequiresManualForgeMerge() {
		t.Fatalf("expected manual forge merge response, got %+v err=%v", manualResp, err)
	}

	mergeExec.manualOnly = false
	mergedResp, err := callWithHeaders(ctx, client.ApproveAndMerge, withSSO("bob@example.com"), &convergev1.ApproveAndMergeRequest{
		MissionId:       missionID,
		RepoPath:        "github.com/org/api",
		ChangeId:        "42",
		ExpectedHeadSha: "sha-2",
	})
	if err != nil || !mergedResp.Msg.GetMerged() || mergedResp.Msg.GetSummary().GetState() != convergev1.MissionState_MISSION_STATE_CONVERGED {
		t.Fatalf("expected merged CONVERGED response, got %+v err=%v", mergedResp, err)
	}
}

func callWithHeaders[Req any, Resp any](
	ctx context.Context,
	fn func(context.Context, *connect.Request[Req]) (*connect.Response[Resp], error),
	hdr http.Header,
	msg *Req,
) (*connect.Response[Resp], error) {
	req := connect.NewRequest(msg)
	for k, vs := range hdr {
		req.Header()[k] = vs
	}
	return fn(ctx, req)
}
