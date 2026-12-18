package api

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	convergev1 "github.com/divergedev/converge/gen/converge/v1"
	"github.com/divergedev/converge/gen/converge/v1/convergev1connect"
	"github.com/divergedev/converge/pkg/auth"
	"github.com/divergedev/converge/pkg/converge"
	"github.com/divergedev/converge/pkg/index"
	"github.com/divergedev/converge/pkg/ingest"
	"github.com/divergedev/converge/pkg/planner"
	"github.com/divergedev/converge/pkg/residency"
)

func signTestRS256JWT(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdrJSON, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT", "kid": kid})
	claimsJSON, _ := json.Marshal(claims)
	signingInput := base64.RawURLEncoding.EncodeToString(hdrJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	sum := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatalf("sign RS256: %v", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestPhase5_SovereignCellResidencyIsolationAndTokenVault(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}

	euResidency := &residency.Config{
		Mode:                residency.ModeSovereignCell,
		CellRegion:          "eu",
		AllowedOrigins:      []string{"https://eu.converge.example"},
		AllowedCloudRegions: []string{"europe-west4", "europe-west1", "europe-west3"},
		Auth: residency.AuthResidencyConfig{
			RequiredJWTAudience:     "converge-eu",
			AllowedPrincipalRegions: []string{"eu"},
		},
		Repos: residency.ReposResidencyConfig{
			AllowedDataRegions: []string{"eu", "shared"},
		},
		Connectors: residency.ConnectorsResidencyConfig{
			WikiDoc: residency.ConnectorEgressPolicy{
				AllowedBaseURLs: []string{"https://wiki.eu.example"},
				ReadOnly:        true,
			},
			LLMEgress: residency.LLMEgressPolicy{
				ForbidGlobalLocation:   true,
				AllowedFallbackRegions: []string{"europe-west4", "europe-west1", "europe-west3"},
				CacheKeyScope:          "region_tenant_mission",
			},
		},
	}

	usResidency := &residency.Config{
		Mode:                residency.ModeSovereignCell,
		CellRegion:          "us",
		AllowedOrigins:      []string{"https://us.converge.example"},
		AllowedCloudRegions: []string{"us-central1"},
		Auth: residency.AuthResidencyConfig{
			RequiredJWTAudience:     "converge-us",
			AllowedPrincipalRegions: []string{"us"},
		},
		Repos: residency.ReposResidencyConfig{
			AllowedDataRegions: []string{"us", "shared"},
		},
	}

	pol := auth.DefaultPolicy()
	pol.Visibility.ForceRestrictedWhen = nil
	engine, err := auth.NewPolicyEngine(pol)
	if err != nil {
		t.Fatalf("NewPolicyEngine: %v", err)
	}

	store := index.NewMemoryStore()
	vault, err := auth.NewEncryptedTokenVault(auth.DeriveVaultKey("phase5-eu-cell-key"), store)
	if err != nil {
		t.Fatalf("NewEncryptedTokenVault: %v", err)
	}

	// Gate 1: US OIDC JWT rejected (CodeUnauthenticated) by EU cell; EU JWT without eu region denied.
	euOIDC := auth.NewOIDCJWTAuthenticator(auth.OIDCJWTConfig{
		Issuer:       "https://idp.example",
		Audience:     euResidency.Auth.RequiredJWTAudience,
		StaticKeys:   map[string]crypto.PublicKey{"kid-1": &rsaKey.PublicKey},
		RegionsClaim: "regions",
		RolesClaim:   "roles",
	})
	gwAuth, err := auth.NewGatewayHeaderAuthenticator(auth.GatewayHeaderConfig{
		HMACSecret: "phase5-eu-gw-secret",
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewGatewayHeaderAuthenticator: %v", err)
	}

	euServer := NewServer(Config{
		Authenticator:       &auth.ChainAuthenticator{Authenticators: []auth.Authenticator{gwAuth, euOIDC}},
		Authorizer:          engine,
		Residency:           euResidency,
		TokenVault:          vault,
		ConfirmationBaseURL: "https://eu.converge.example/confirm",
		AllowedOrigins:      euResidency.AllowedOrigins,
		Controller:          &spyController{},
		RunIndex:            store,
		MissionIndex:        store,
		MissionController:   &stubMissionCtrl{},
	})
	euMux := http.NewServeMux()
	euServer.Register(euMux)
	euHTTP := httptest.NewServer(euMux)
	defer euHTTP.Close()
	euClient := convergev1connect.NewConvergeServiceClient(http.DefaultClient, euHTTP.URL)

	usJWT := signTestRS256JWT(t, rsaKey, "kid-1", map[string]any{
		"iss":     "https://idp.example",
		"aud":     "converge-us",
		"sub":     "alice@example.com",
		"email":   "alice@example.com",
		"roles":   []string{"platform-admin"},
		"regions": []string{"us"},
		"exp":     now.Add(time.Hour).Unix(),
	})
	if _, err := callWithHeaders(ctx, euClient.GetCallerIdentity, http.Header{
		"Authorization": []string{"Bearer " + usJWT},
	}, &convergev1.GetCallerIdentityRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("expected CodeUnauthenticated for US JWT against EU cell, got %v (%v)", connect.CodeOf(err), err)
	}

	euAudWrongRegionJWT := signTestRS256JWT(t, rsaKey, "kid-1", map[string]any{
		"iss":     "https://idp.example",
		"aud":     "converge-eu",
		"sub":     "alice@example.com",
		"email":   "alice@example.com",
		"roles":   []string{"platform-admin"},
		"regions": []string{"us"},
		"exp":     now.Add(time.Hour).Unix(),
	})
	if _, err := callWithHeaders(ctx, euClient.GetCallerIdentity, http.Header{
		"Authorization": []string{"Bearer " + euAudWrongRegionJWT},
	}, &convergev1.GetCallerIdentityRequest{}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected CodePermissionDenied for us-only principal against EU cell, got %v (%v)", connect.CodeOf(err), err)
	}

	// Gate 2: US cell rejects data_region=eu repo/mission submit, and masks cross-region reads as 404 NotFound.
	usGW, _ := auth.NewGatewayHeaderAuthenticator(auth.GatewayHeaderConfig{
		HMACSecret: "phase5-us-gw-secret",
		Now:        func() time.Time { return now },
	})
	usServer := NewServer(Config{
		Authenticator:     usGW,
		Authorizer:        engine,
		Residency:         usResidency,
		AllowedOrigins:    usResidency.AllowedOrigins,
		Directory:         stubDirectory{scopes: map[string]auth.RepoScope{"github.com/org/eu-only": {RepoPath: "github.com/org/eu-only", Team: "platform", DataRegion: "eu", TierFloor: converge.AutonomyTier1Scoped}}},
		Controller:        &spyController{},
		RunIndex:          store,
		MissionIndex:      store,
		MissionController: &stubMissionCtrl{},
	})
	usMux := http.NewServeMux()
	usServer.Register(usMux)
	usHTTP := httptest.NewServer(usMux)
	defer usHTTP.Close()
	usClient := convergev1connect.NewConvergeServiceClient(http.DefaultClient, usHTTP.URL)

	_ = store.UpsertRun(ctx, index.RunRecord{
		WorkflowID: "wf-eu-1",
		RunID:      "r-eu-1",
		DataRegion: "eu",
		Team:       "platform",
		RepoPath:   "github.com/org/eu-only",
		Visibility: auth.VisibilityOrgWide,
		State:      "RUNNING",
		UpdatedAt:  now,
	})
	_ = store.UpsertMission(ctx, index.MissionRecord{
		MissionID:  "m-eu-only",
		DataRegion: "eu",
		Team:       "platform",
		Visibility: auth.VisibilityOrgWide,
		Title:      "EU Only Mission",
		CreatedBy:  "alice@eu.example",
		CreatedAt:  now,
		UpdatedAt:  now,
	})

	usSSO := func(email string) http.Header {
		ts := now.Format(time.RFC3339)
		h := http.Header{}
		h.Set("Origin", "https://us.converge.example")
		h.Set("X-Auth-Request-Email", email)
		h.Set("X-Auth-Request-Groups", "platform-admin")
		h.Set("X-Auth-Request-Regions", "us")
		h.Set("X-Auth-Request-Auth-Time", ts)
		h.Set("X-Converge-Proxy-Timestamp", ts)
		h.Set("X-Converge-Proxy-Signature", auth.SignGatewayHeaders("phase5-us-gw-secret", auth.GatewaySignedHeaders{
			Timestamp: ts,
			Email:     email,
			Groups:    "platform-admin",
			Regions:   "us",
			AuthTime:  ts,
		}))
		return h
	}

	if _, err := callWithHeaders(ctx, usClient.SubmitWorkOrder, usSSO("us-admin@example.com"), &convergev1.SubmitWorkOrderRequest{
		Spec: &convergev1.SubmitWorkOrderRequest_Task{
			Task: &convergev1.RepoTaskSpec{
				RepoPath: "github.com/org/eu-only",
				Order: &convergev1.WorkOrder{
					RunId:         "wo-cross",
					Team:          "platform",
					DataRegion:    "eu",
					IntentSummary: "should be rejected by us cell",
				},
			},
		},
	}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected CodePermissionDenied submitting eu repo to us cell, got %v (%v)", connect.CodeOf(err), err)
	}

	if _, err := callWithHeaders(ctx, usClient.CreateMission, usSSO("us-admin@example.com"), &convergev1.CreateMissionRequest{
		Title:       "Cross Region",
		DataRegion:  "eu",
		Team:        "platform",
		TargetRepos: []string{"github.com/org/eu-only"},
	}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected CodePermissionDenied creating eu mission in us cell, got %v (%v)", connect.CodeOf(err), err)
	}

	if _, err := callWithHeaders(ctx, usClient.GetRunDetail, usSSO("us-admin@example.com"), &convergev1.GetRunDetailRequest{
		WorkflowId: "wf-eu-1",
	}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("expected 404 CodeNotFound reading eu run from us cell, got %v (%v)", connect.CodeOf(err), err)
	}

	if _, err := callWithHeaders(ctx, usClient.GetMissionDetail, usSSO("us-admin@example.com"), &convergev1.GetMissionDetailRequest{
		MissionId: "m-eu-only",
	}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("expected 404 CodeNotFound reading eu mission from us cell, got %v (%v)", connect.CodeOf(err), err)
	}

	// Gate 3: EU HTTPPlanner rejects locations/global, retries strictly europe-west4->europe-west1->europe-west3, isolates cache key.
	if _, err := planner.NewHTTPPlanner(planner.HTTPPlannerConfig{
		Endpoint:  "https://aiplatform.googleapis.com/v1/projects/p/locations/global",
		Residency: euResidency,
	}); err == nil {
		t.Fatal("expected NewHTTPPlanner to reject locations/global")
	}
	var llmAttempts []string
	var llmCacheKeys []string
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		reg := r.Header.Get("X-Converge-LLM-Region")
		llmAttempts = append(llmAttempts, reg)
		llmCacheKeys = append(llmCacheKeys, r.Header.Get("X-Converge-Cache-Key"))
		if reg != "europe-west3" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		planJSON, _ := json.Marshal(planner.PlanResponse{
			ReplyMarkdown: "EU isolated",
			DraftSpec:     planner.SpecDraft{ProblemStatement: "EU fix"},
			Plan:          planner.ExecutionPlan{EffectiveTier: converge.AutonomyTier1Scoped},
		})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": string(planJSON)}}},
		})
	}))
	defer llmSrv.Close()
	euResidency.Connectors.LLMEgress.AllowedEndpoints = []string{llmSrv.URL}
	hp, err := planner.NewHTTPPlanner(planner.HTTPPlannerConfig{Endpoint: llmSrv.URL, Residency: euResidency})
	if err != nil {
		t.Fatalf("NewHTTPPlanner eu: %v", err)
	}
	if _, err := hp.PlanTurn(ctx, planner.PlanRequest{MissionID: "m-eu-only", DataRegion: "eu", TenantID: "hosp-eu"}); err != nil {
		t.Fatalf("PlanTurn eu fallback: %v", err)
	}
	if strings.Join(llmAttempts, ",") != "europe-west4,europe-west1,europe-west3" || llmCacheKeys[0] == "" {
		t.Fatalf("unexpected EU LLM fallback/cache behavior: attempts=%v keys=%v", llmAttempts, llmCacheKeys)
	}

	// Gate 4 + ConnectRPC OAuth endpoints: ReadBroker & EncryptedTokenVault enforce read_only and region AAD + ListConnectedOAuth/RevokeConnectedOAuth.
	if err := vault.PutConnectorToken(ctx, "eu-eng@example.com", "eu", "wiki_doc", auth.OAuthToken{
		AccessToken: "eu-wiki-tok",
		Scopes:      []string{"read:space"},
		ExpiresAt:   now.Add(2 * time.Hour),
	}); err != nil {
		t.Fatalf("PutConnectorToken eu: %v", err)
	}
	if err := vault.PutConnectorToken(ctx, "eu-eng@example.com", "us", "issue_tracker", auth.OAuthToken{
		AccessToken: "us-issue-tok",
		Scopes:      []string{"read:issues"},
		ExpiresAt:   now.Add(2 * time.Hour),
	}); err != nil {
		t.Fatalf("PutConnectorToken us: %v", err)
	}
	// Copying US blob directly into EU slot in backing TokenBlobStore must fail AAD check when opened as EU.
	usBlob, _ := store.GetTokenBlob(ctx, "eu-eng@example.com", "us", "issue_tracker")
	tampered := usBlob
	tampered.DataRegion = "eu"
	_ = store.PutTokenBlob(ctx, tampered)
	if _, err := vault.GetConnectorToken(ctx, "eu-eng@example.com", "eu", "issue_tracker"); err == nil {
		t.Fatal("expected US ciphertext replayed into EU region to fail AES-GCM AAD verification")
	}
	_ = store.DeleteTokenBlob(ctx, "eu-eng@example.com", "eu", "issue_tracker")

	// ReadBroker rejects read_only=false under EU sovereign cell.
	nonReadOnlyBroker := ingest.NewReadBroker([]ingest.AllowlistRule{
		{
			ID:             "bad-rw",
			ConnectorID:    "wiki_doc",
			Kind:           ingest.SourceWikiDoc,
			Host:           "wiki.eu.example",
			AllowedTeams:   []string{"platform"},
			AllowedRegions: []string{"eu"},
			ReadOnly:       false,
			AuthMode:       "delegated_user_oauth",
		},
	}, &tokenCapturingConnector{id: "wiki_doc", kind: ingest.SourceWikiDoc}).WithTokenVault(vault).WithResidency(euResidency)
	if _, err := nonReadOnlyBroker.Fetch(ctx, ingest.FetchRequest{
		MissionID:  "m-eu-only",
		Kind:       ingest.SourceWikiDoc,
		URL:        "https://wiki.eu.example/page/1",
		Team:       "platform",
		DataRegion: "eu",
		Principal:  auth.Principal{ID: "eu-eng@example.com"},
		ReadScope:  auth.ReadScope{ReadableTeams: []string{"platform"}, AllowedRegions: []string{"eu"}},
	}); !errors.Is(err, ingest.ErrAllowlistDenied) {
		t.Fatalf("expected ErrAllowlistDenied when rule read_only=false violates EU residency policy, got %v", err)
	}

	// Verify GetCallerIdentity, ListConnectedOAuth, and RevokeConnectedOAuth via ConnectRPC!
	euSSO := func(email string, includeOrigin bool) http.Header {
		ts := now.Format(time.RFC3339)
		h := http.Header{}
		if includeOrigin {
			h.Set("Origin", "https://eu.converge.example")
		}
		h.Set("X-Auth-Request-Email", email)
		h.Set("X-Auth-Request-Groups", "platform-admin")
		h.Set("X-Auth-Request-Regions", "eu")
		h.Set("X-Auth-Request-Auth-Time", ts)
		h.Set("X-Converge-Proxy-Timestamp", ts)
		h.Set("X-Converge-Proxy-Signature", auth.SignGatewayHeaders("phase5-eu-gw-secret", auth.GatewaySignedHeaders{
			Timestamp: ts,
			Email:     email,
			Groups:    "platform-admin",
			Regions:   "eu",
			AuthTime:  ts,
		}))
		return h
	}

	idResp, err := callWithHeaders(ctx, euClient.GetCallerIdentity, euSSO("eu-eng@example.com", true), &convergev1.GetCallerIdentityRequest{})
	if err != nil {
		t.Fatalf("GetCallerIdentity eu: %v", err)
	}
	if idResp.Msg.GetIdentity().GetCellRegion() != "eu" || len(idResp.Msg.GetIdentity().GetConnectedOauthConnectors()) != 1 || idResp.Msg.GetIdentity().GetConnectedOauthConnectors()[0] != "wiki_doc" {
		t.Fatalf("unexpected GetCallerIdentity response: %+v", idResp.Msg.GetIdentity())
	}

	listResp, err := callWithHeaders(ctx, euClient.ListConnectedOAuth, euSSO("eu-eng@example.com", true), &convergev1.ListConnectedOAuthRequest{})
	if err != nil {
		t.Fatalf("ListConnectedOAuth eu: %v", err)
	}
	if listResp.Msg.GetDataRegion() != "eu" || len(listResp.Msg.GetAccounts()) != 1 || listResp.Msg.GetAccounts()[0].GetConnector() != "wiki_doc" {
		t.Fatalf("unexpected ListConnectedOAuth response: %+v", listResp.Msg)
	}

	// CLI_JWT cannot revoke delegated OAuth connections without interactive confirmation.
	euCLIJWT := signTestRS256JWT(t, rsaKey, "kid-1", map[string]any{
		"iss":     "https://idp.example",
		"aud":     "converge-eu",
		"sub":     "eu-eng@example.com",
		"email":   "eu-eng@example.com",
		"roles":   []string{"platform-admin"},
		"regions": []string{"eu"},
		"exp":     now.Add(time.Hour).Unix(),
	})
	if _, err := callWithHeaders(ctx, euClient.RevokeConnectedOAuth, http.Header{
		"Authorization": []string{"Bearer " + euCLIJWT},
	}, &convergev1.RevokeConnectedOAuthRequest{Connector: "wiki_doc"}); connect.CodeOf(err) != connect.CodePermissionDenied || !strings.Contains(err.Error(), "HUMAN_CONFIRMATION_REQUIRED") {
		t.Fatalf("expected HUMAN_CONFIRMATION_REQUIRED on CLI_JWT RevokeConnectedOAuth, got %v (%v)", connect.CodeOf(err), err)
	}

	// WEB_INTERACTIVE without matching Origin fails CSRF check.
	if _, err := callWithHeaders(ctx, euClient.RevokeConnectedOAuth, euSSO("eu-eng@example.com", false), &convergev1.RevokeConnectedOAuthRequest{
		Connector: "wiki_doc",
	}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected CSRF PermissionDenied without Origin, got %v (%v)", connect.CodeOf(err), err)
	}

	// WEB_INTERACTIVE with Origin revokes EU token cleanly.
	revResp, err := callWithHeaders(ctx, euClient.RevokeConnectedOAuth, euSSO("eu-eng@example.com", true), &convergev1.RevokeConnectedOAuthRequest{
		Connector: "wiki_doc",
	})
	if err != nil || !revResp.Msg.GetRevoked() || revResp.Msg.GetDataRegion() != "eu" {
		t.Fatalf("expected RevokeConnectedOAuth success, got %+v err=%v", revResp, err)
	}
	listAfter, err := callWithHeaders(ctx, euClient.ListConnectedOAuth, euSSO("eu-eng@example.com", true), &convergev1.ListConnectedOAuthRequest{})
	if err != nil || len(listAfter.Msg.GetAccounts()) != 0 {
		t.Fatalf("expected 0 EU connected accounts after revoke, got %+v err=%v", listAfter, err)
	}
}

type tokenCapturingConnector struct {
	id   string
	kind ingest.SourceKind
}

func (c *tokenCapturingConnector) ID() string              { return c.id }
func (c *tokenCapturingConnector) Kind() ingest.SourceKind { return c.kind }
func (c *tokenCapturingConnector) CanHandle(_ string) bool { return true }
func (c *tokenCapturingConnector) FetchSnapshot(_ context.Context, req ingest.FetchRequest) (ingest.SourceSnapshot, error) {
	return ingest.SourceSnapshot{
		CanonicalURI:     req.URL,
		ExternalRevision: "rev-1",
		Title:            "EU Wiki Page",
		SanitizedSummary: "Clean summary",
		RawFramedText:    "Clean body",
	}, nil
}

func TestSovereignCellEmptyRegionFailsClosedOnVault(t *testing.T) {
	key, err := auth.ParseOrDeriveVaultKey("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	store := index.NewMemoryStore()
	vault, err := auth.NewEncryptedTokenVault(key, store)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	srv := NewServer(Config{
		AuthToken: "unused-test-token",
		Residency: &residency.Config{
			Mode:           residency.ModeSovereignCell,
			CellRegion:     "",
			AllowedOrigins: []string{"https://studio.example.com"},
		},
		TokenVault: vault,
	})
	ctx := auth.WithPrincipal(context.Background(), auth.Principal{
		ID:       "eu@example.com",
		Kind:     auth.PrincipalHuman,
		Channel:  auth.ChannelWebInteractive,
		AuthTime: now,
	})
	if _, err := srv.ListConnectedOAuth(ctx, connect.NewRequest(&convergev1.ListConnectedOAuthRequest{})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("expected FailedPrecondition when sovereign_cell has empty cell_region on ListConnectedOAuth, got %v", err)
	}
	if _, err := srv.RevokeConnectedOAuth(ctx, connect.NewRequest(&convergev1.RevokeConnectedOAuthRequest{Connector: "wiki_doc"})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("expected FailedPrecondition when sovereign_cell has empty cell_region on RevokeConnectedOAuth, got %v", err)
	}
}
