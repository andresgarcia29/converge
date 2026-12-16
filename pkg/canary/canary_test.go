package canary

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/divergedev/converge/pkg/activities"
)

type spyReverter struct {
	repo   string
	sha    string
	branch string
	reason string
}

func (s *spyReverter) CreateRevertChange(_ context.Context, repoPath, commitSHA, targetBranch, reason string) (string, error) {
	s.repo = repoPath
	s.sha = commitSHA
	s.branch = targetBranch
	s.reason = reason
	return "rev-91", nil
}

type memCircuitStore struct {
	mu      sync.Mutex
	state   CircuitState
	loads   atomic.Int32
	saves   atomic.Int32
	loadErr error
	saveErr error
}

func (m *memCircuitStore) LoadCircuitState(context.Context) (CircuitState, error) {
	m.loads.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loadErr != nil {
		return CircuitState{}, m.loadErr
	}
	return m.state, nil
}

func (m *memCircuitStore) SaveCircuitState(_ context.Context, state CircuitState) error {
	m.saves.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saveErr != nil {
		return m.saveErr
	}
	m.state = state
	return nil
}

func TestWebhookHandler_TripsCircuitBreakerAndReverts(t *testing.T) {
	breaker := &CircuitBreakerFlags{}
	rev := &spyReverter{}
	handler := NewWebhookHandler(WebhookConfig{
		AuthToken: "canary-secret",
		Breaker:   breaker,
		Reverter:  rev,
	})

	body, _ := json.Marshal(Event{
		RepoPath:     "org/payments",
		MergedSHA:    "badcommit99",
		TargetBranch: "main",
		Environment:  "staging",
		Severity:     "degraded",
		Reason:       "error_rate_spike",
	})

	// Unauthorized returns 401.
	unauthReq := httptest.NewRequest(http.MethodPost, "/webhooks/canary", bytes.NewReader(body))
	unauthRec := httptest.NewRecorder()
	handler.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauthRec.Code)
	}

	req := httptest.NewRequest(http.MethodPost, "/webhooks/canary", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer canary-secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d (%s)", rec.Code, rec.Body.String())
	}

	flags, err := breaker.GetControlFlags(t.Context())
	if err != nil || !flags.AutoMergePaused {
		t.Fatalf("expected AutoMergePaused=true after canary alert, got %+v err=%v", flags, err)
	}
	if rev.sha != "badcommit99" || rev.repo != "org/payments" {
		t.Fatalf("expected revert triggered for badcommit99, got %+v", rev)
	}

	breaker.Reset()
	flagsAfter, err := (&CircuitBreakerFlags{
		Inner: staticFlags(activities.ControlFlags{Paused: false, AutoMergePaused: false}),
	}).GetControlFlags(t.Context())
	if err != nil || flagsAfter.AutoMergePaused {
		t.Fatalf("expected clean flags after reset, got %+v err=%v", flagsAfter, err)
	}
}

func TestCircuitBreakerFlags_CrossReplicaPropagationAndReset(t *testing.T) {
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 16, 4, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	store := &memCircuitStore{}
	replicaA := &CircuitBreakerFlags{
		Inner:    staticFlags(activities.ControlFlags{}),
		Store:    store,
		CacheTTL: 5 * time.Second,
		Now:      nowFn,
	}
	replicaB := &CircuitBreakerFlags{
		Inner:    staticFlags(activities.ControlFlags{}),
		Store:    store,
		CacheTTL: 5 * time.Second,
		Now:      nowFn,
	}

	handlerA := NewWebhookHandler(WebhookConfig{AuthToken: "tok", Breaker: replicaA})
	handlerB := NewWebhookHandler(WebhookConfig{AuthToken: "tok", Breaker: replicaB})

	// Initial read on replica B caches clean state.
	flagsB, err := replicaB.GetControlFlags(t.Context())
	if err != nil || flagsB.AutoMergePaused {
		t.Fatalf("initial replica B flags = (%+v, %v), want open", flagsB, err)
	}
	if got := store.loads.Load(); got != 1 {
		t.Fatalf("expected 1 load on initial check, got %d", got)
	}

	// Second read within TTL must hit local cache without another LoadCircuitState call.
	advance(2 * time.Second)
	if _, err := replicaB.GetControlFlags(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := store.loads.Load(); got != 1 {
		t.Fatalf("expected cache hit within TTL, loads=%d", got)
	}

	// Trip on replica A via HTTP POST.
	body, _ := json.Marshal(Event{
		RepoPath:  "org/payments",
		MergedSHA: "bad123",
		Severity:  "critical",
		Reason:    "slo_burn",
	})
	tripReq := httptest.NewRequest(http.MethodPost, "/webhooks/canary", bytes.NewReader(body))
	tripReq.Header.Set("Authorization", "Bearer tok")
	tripRec := httptest.NewRecorder()
	handlerA.ServeHTTP(tripRec, tripReq)
	if tripRec.Code != http.StatusAccepted {
		t.Fatalf("POST /webhooks/canary = %d (%s), want 202", tripRec.Code, tripRec.Body.String())
	}

	// Advance past replica B cache TTL -> replica B observes tripped state.
	advance(4 * time.Second)
	flagsB, err = replicaB.GetControlFlags(t.Context())
	if err != nil || !flagsB.AutoMergePaused {
		t.Fatalf("expected replica B to observe tripped state, got flags=%+v err=%v", flagsB, err)
	}

	// GET /webhooks/canary unauthorized returns 401, authorized returns tripped state.
	unauthGet := httptest.NewRecorder()
	handlerB.ServeHTTP(unauthGet, httptest.NewRequest(http.MethodGet, "/webhooks/canary", nil))
	if unauthGet.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET = %d, want 401", unauthGet.Code)
	}
	authGetReq := httptest.NewRequest(http.MethodGet, "/webhooks/canary", nil)
	authGetReq.Header.Set("Authorization", "Bearer tok")
	authGetRec := httptest.NewRecorder()
	handlerB.ServeHTTP(authGetRec, authGetReq)
	if authGetRec.Code != http.StatusOK {
		t.Fatalf("authenticated GET = %d, want 200", authGetRec.Code)
	}
	var gotState CircuitState
	if err := json.Unmarshal(authGetRec.Body.Bytes(), &gotState); err != nil {
		t.Fatal(err)
	}
	if !gotState.Tripped || gotState.Reason != "slo_burn" {
		t.Fatalf("unexpected GET state: %+v", gotState)
	}

	// DELETE /webhooks/canary on replica B resets both replica B and replica A (after TTL).
	delReq := httptest.NewRequest(http.MethodDelete, "/webhooks/canary", nil)
	delReq.Header.Set("Authorization", "Bearer tok")
	delRec := httptest.NewRecorder()
	handlerB.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE /webhooks/canary = %d (%s), want 200", delRec.Code, delRec.Body.String())
	}

	advance(6 * time.Second)
	flagsA, err := replicaA.GetControlFlags(t.Context())
	if err != nil || flagsA.AutoMergePaused {
		t.Fatalf("expected replica A to observe reset, got flags=%+v err=%v", flagsA, err)
	}
}

func TestCircuitBreakerFlags_FailClosedOnStoreErrors(t *testing.T) {
	store := &memCircuitStore{}
	now := time.Date(2026, 12, 16, 4, 0, 0, 0, time.UTC)
	breaker := &CircuitBreakerFlags{
		Inner:    staticFlags(activities.ControlFlags{}),
		Store:    store,
		CacheTTL: time.Second,
		Now:      func() time.Time { return now },
	}
	handler := NewWebhookHandler(WebhookConfig{AuthToken: "tok", Breaker: breaker})

	// 1. Load error fails closed.
	store.loadErr = errors.New("gcs unavailable")
	flags, err := breaker.GetControlFlags(t.Context())
	if err == nil || !flags.AutoMergePaused {
		t.Fatalf("expected fail-closed AutoMergePaused=true on LoadCircuitState error, got flags=%+v err=%v", flags, err)
	}
	store.loadErr = nil

	// 2. Save error on TripContext returns error (and HTTP 502) while keeping local breaker tripped.
	store.saveErr = errors.New("gcs write failed")
	body, _ := json.Marshal(Event{RepoPath: "org/svc", MergedSHA: "sha1", Severity: "critical", Reason: "oom"})
	postReq := httptest.NewRequest(http.MethodPost, "/webhooks/canary", bytes.NewReader(body))
	postReq.Header.Set("Authorization", "Bearer tok")
	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 when SaveCircuitState fails on POST, got %d", postRec.Code)
	}
	flags, err = breaker.GetControlFlags(t.Context())
	if err != nil || !flags.AutoMergePaused {
		t.Fatalf("expected local fail-closed trip despite store write error, got flags=%+v err=%v", flags, err)
	}

	// 3. Save error on ResetContext returns error (and HTTP 502) and preserves tripped state.
	delReq := httptest.NewRequest(http.MethodDelete, "/webhooks/canary", nil)
	delReq.Header.Set("Authorization", "Bearer tok")
	delRec := httptest.NewRecorder()
	handler.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 when SaveCircuitState fails on DELETE, got %d", delRec.Code)
	}
	if st := breaker.Status(); !st.Tripped {
		t.Fatalf("expected breaker to remain tripped after failed reset, got %+v", st)
	}
}

type staticFlags activities.ControlFlags

func (s staticFlags) GetControlFlags(context.Context) (activities.ControlFlags, error) {
	return activities.ControlFlags(s), nil
}
