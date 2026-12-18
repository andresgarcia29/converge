package index

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/divergedev/converge/pkg/auth"
	"github.com/jackc/pgx/v5/pgconn"
)

func runStoreConformanceTests(t *testing.T, newStore func(t *testing.T) RunIndex) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("upsert_monotonic_and_pagination", func(t *testing.T) {
		store := newStore(t)
		t.Cleanup(func() { _ = store.Close() })

		r1 := RunRecord{
			WorkflowID:          "wf-1",
			RunID:               "run-1",
			MissionID:           "mission-1",
			Kind:                "repo_task",
			DataRegion:          "us-central1",
			Team:                "platform",
			Environment:         "prod",
			TenantID:            "",
			RepoPath:            "github.com/org/svc-a",
			Visibility:          auth.VisibilityTeamScoped,
			Tier:                "tier_1_scoped",
			Priority:            "p1_fleet",
			State:               "RUNNING",
			WaitingOn:           "",
			Attempts:            1,
			MaxAttempts:         3,
			SpendCentsUSD:       120,
			IntentSummarySHA256: "abc123",
			SnapshotJSON:        []byte(`{"step":"implement"}`),
			StateVersion:        2,
			CreatedAt:           now.Add(-10 * time.Minute),
			UpdatedAt:           now.Add(-5 * time.Minute),
		}
		if err := store.UpsertRun(ctx, r1); err != nil {
			t.Fatalf("UpsertRun(r1): %v", err)
		}

		// Older state_version must be ignored.
		stale := r1
		stale.State = "QUEUED"
		stale.StateVersion = 1
		stale.UpdatedAt = now
		if err := store.UpsertRun(ctx, stale); err != nil {
			t.Fatalf("UpsertRun(stale): %v", err)
		}
		scope := auth.ReadScope{GlobalRead: true}
		got, err := store.GetRun(ctx, scope, "wf-1")
		if err != nil {
			t.Fatalf("GetRun(wf-1): %v", err)
		}
		if got.State != "RUNNING" || got.StateVersion != 2 {
			t.Fatalf("expected RUNNING v2 after stale upsert, got %q v%d", got.State, got.StateVersion)
		}

		// Seed two more runs to verify filtering & pagination.
		r2 := r1
		r2.WorkflowID = "wf-2"
		r2.RunID = "run-2"
		r2.State = "WAITING_APPROVAL"
		r2.WaitingOn = "platform-lead"
		r2.SpendCentsUSD = 300
		r2.Attempts = 3
		r2.StateVersion = 1
		r2.UpdatedAt = now.Add(-2 * time.Minute)
		if err := store.UpsertRun(ctx, r2); err != nil {
			t.Fatalf("UpsertRun(r2): %v", err)
		}

		r3 := r1
		r3.WorkflowID = "wf-3"
		r3.RunID = "run-3"
		r3.Team = "payments"
		r3.Visibility = auth.VisibilityOrgWide
		r3.State = "MERGED"
		r3.SpendCentsUSD = 80
		r3.Attempts = 2
		r3.StateVersion = 1
		r3.UpdatedAt = now.Add(-1 * time.Minute)
		if err := store.UpsertRun(ctx, r3); err != nil {
			t.Fatalf("UpsertRun(r3): %v", err)
		}

		page1, err := store.ListRuns(ctx, scope, ListRunsFilter{PageSize: 2})
		if err != nil {
			t.Fatalf("ListRuns page1: %v", err)
		}
		if page1.TotalCount != 3 || len(page1.Runs) != 2 || page1.NextPageToken == "" {
			t.Fatalf("unexpected page1: total=%d len=%d next=%q", page1.TotalCount, len(page1.Runs), page1.NextPageToken)
		}
		page2, err := store.ListRuns(ctx, scope, ListRunsFilter{PageSize: 2, PageToken: page1.NextPageToken})
		if err != nil {
			t.Fatalf("ListRuns page2: %v", err)
		}
		if len(page2.Runs) != 1 || page2.NextPageToken != "" {
			t.Fatalf("unexpected page2: len=%d next=%q", len(page2.Runs), page2.NextPageToken)
		}

		inbox, err := store.ListActionInbox(ctx, scope, 10)
		if err != nil {
			t.Fatalf("ListActionInbox: %v", err)
		}
		if len(inbox) != 1 || inbox[0].Run.WorkflowID != "wf-2" || inbox[0].RequiredAction != "approve" {
			t.Fatalf("unexpected action inbox: %+v", inbox)
		}

		summary, err := store.GetFactorySummary(ctx, scope, 24*time.Hour)
		if err != nil {
			t.Fatalf("GetFactorySummary: %v", err)
		}
		if summary.TotalRuns != 3 || summary.WaitingApprovalRuns != 1 || summary.MergedRuns != 1 || summary.ActiveRuns != 1 {
			t.Fatalf("unexpected summary counts: %+v", summary)
		}
		if summary.SpendCentsUSD != 500 || summary.AvgAttempts != 2.0 {
			t.Fatalf("unexpected spend/avg: spend=%d avg=%v", summary.SpendCentsUSD, summary.AvgAttempts)
		}
	})

	t.Run("tenant_region_visibility_and_404_masking", func(t *testing.T) {
		store := newStore(t)
		t.Cleanup(func() { _ = store.Close() })

		runs := []RunRecord{
			{
				WorkflowID: "wf-hosp-a", RunID: "r1", DataRegion: "us-central1",
				Team: "platform", TenantID: "hosp-a", RepoPath: "github.com/org/a",
				Visibility: auth.VisibilityTeamScoped, State: "ESCALATED", WaitingOn: "eng",
				SpendCentsUSD: 100, Attempts: 1, StateVersion: 1, UpdatedAt: now,
			},
			{
				WorkflowID: "wf-hosp-b", RunID: "r2", DataRegion: "us-central1",
				Team: "platform", TenantID: "hosp-b", RepoPath: "github.com/org/b",
				Visibility: auth.VisibilityOrgWide, State: "ESCALATED", WaitingOn: "eng",
				SpendCentsUSD: 999, Attempts: 4, StateVersion: 1, UpdatedAt: now,
			},
			{
				WorkflowID: "wf-eu", RunID: "r3", DataRegion: "eu-west1",
				Team: "platform", TenantID: "hosp-a", RepoPath: "github.com/org/eu",
				Visibility: auth.VisibilityOrgWide, State: "RUNNING",
				SpendCentsUSD: 50, Attempts: 1, StateVersion: 1, UpdatedAt: now,
			},
			{
				WorkflowID: "wf-restricted", RunID: "r4", DataRegion: "us-central1",
				Team: "platform", TenantID: "", RepoPath: "github.com/org/sec",
				Visibility: auth.VisibilityRestricted, State: "RUNNING",
				SpendCentsUSD: 50, Attempts: 1, StateVersion: 1, UpdatedAt: now,
			},
			{
				WorkflowID: "wf-org", RunID: "r5", DataRegion: "us-central1",
				Team: "payments", TenantID: "", RepoPath: "github.com/org/shared",
				Visibility: auth.VisibilityOrgWide, State: "MERGED",
				SpendCentsUSD: 25, Attempts: 1, StateVersion: 1, UpdatedAt: now,
			},
		}
		for _, r := range runs {
			if err := store.UpsertRun(ctx, r); err != nil {
				t.Fatalf("UpsertRun(%s): %v", r.WorkflowID, err)
			}
			if _, err := store.AppendRunEvent(ctx, r.WorkflowID, "run.started", []byte(`{"ok":true}`)); err != nil {
				t.Fatalf("AppendRunEvent(%s): %v", r.WorkflowID, err)
			}
		}

		hospAScope := auth.ReadScope{
			ReadableTeams:   []string{"platform"},
			ReadableTenants: []string{"hosp-a"},
			AllowedRegions:  []string{"us-central1"},
		}

		// Should see wf-hosp-a and wf-org; MUST NOT see hosp-b, eu-west1, or restricted.
		page, err := store.ListRuns(ctx, hospAScope, ListRunsFilter{})
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		if page.TotalCount != 2 {
			t.Fatalf("expected 2 scoped runs, got %d (%+v)", page.TotalCount, page.Runs)
		}
		for _, deniedID := range []string{"wf-hosp-b", "wf-eu", "wf-restricted"} {
			if _, err := store.GetRun(ctx, hospAScope, deniedID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("GetRun(%s) expected ErrNotFound, got %v", deniedID, err)
			}
			if _, err := store.ListRunEvents(ctx, hospAScope, deniedID, 0, 10); !errors.Is(err, ErrNotFound) {
				t.Fatalf("ListRunEvents(%s) expected ErrNotFound, got %v", deniedID, err)
			}
			if _, err := store.RedactMissionContent(ctx, hospAScope, deniedID, "alice", "test"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("RedactMissionContent(%s) expected ErrNotFound, got %v", deniedID, err)
			}
		}

		inbox, err := store.ListActionInbox(ctx, hospAScope, 10)
		if err != nil {
			t.Fatalf("ListActionInbox: %v", err)
		}
		if len(inbox) != 1 || inbox[0].Run.WorkflowID != "wf-hosp-a" {
			t.Fatalf("expected only wf-hosp-a in inbox, got %+v", inbox)
		}

		summary, err := store.GetFactorySummary(ctx, hospAScope, time.Hour)
		if err != nil {
			t.Fatalf("GetFactorySummary: %v", err)
		}
		if summary.TotalRuns != 2 || summary.SpendCentsUSD != 125 {
			t.Fatalf("summary leaked out-of-scope runs: %+v", summary)
		}

		// GlobalRead in us-central1 still cannot see eu-west1!
		usAdminScope := auth.ReadScope{GlobalRead: true, AllowedRegions: []string{"us-central1"}}
		usPage, err := store.ListRuns(ctx, usAdminScope, ListRunsFilter{})
		if err != nil {
			t.Fatalf("ListRuns(usAdmin): %v", err)
		}
		if usPage.TotalCount != 4 {
			t.Fatalf("expected 4 us-central1 runs for GlobalRead, got %d", usPage.TotalCount)
		}
		if _, err := store.GetRun(ctx, usAdminScope, "wf-eu"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("expected eu run hidden from us-central1 admin, got %v", err)
		}
	})

	t.Run("events_audit_redaction_and_ttl_purge", func(t *testing.T) {
		store := newStore(t)
		t.Cleanup(func() { _ = store.Close() })

		expiredAt := now.Add(-1 * time.Minute)
		futureAt := now.Add(24 * time.Hour)

		if err := store.UpsertRun(ctx, RunRecord{
			WorkflowID: "wf-redact", RunID: "r-redact", MissionID: "m-redact",
			DataRegion: "us-central1", Team: "platform", Visibility: auth.VisibilityTeamScoped,
			RepoPath: "github.com/org/repo", State: "WAITING_APPROVAL", WaitingOn: "sensitive-user-prompt",
			IntentSummarySHA256: "deadbeef", SnapshotJSON: []byte(`{"secret":"prompt"}`),
			ContentExpiresAt: &futureAt, StateVersion: 1, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("UpsertRun(wf-redact): %v", err)
		}
		if err := store.UpsertRun(ctx, RunRecord{
			WorkflowID: "wf-ttl", RunID: "r-ttl", MissionID: "m-ttl",
			DataRegion: "us-central1", Team: "platform", Visibility: auth.VisibilityTeamScoped,
			RepoPath: "github.com/org/repo", State: "MERGED", WaitingOn: "expired-note",
			IntentSummarySHA256: "cafebabe", SnapshotJSON: []byte(`{"secret":"expired"}`),
			ContentExpiresAt: &expiredAt, StateVersion: 1, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("UpsertRun(wf-ttl): %v", err)
		}

		ev1, err := store.AppendRunEvent(ctx, "wf-redact", "plan.proposed", []byte(`{"prompt":"secret"}`))
		if err != nil || ev1.Seq != 1 {
			t.Fatalf("AppendRunEvent 1: %+v err=%v", ev1, err)
		}
		ev2, err := store.AppendRunEvent(ctx, "wf-redact", "verify.passed", []byte(`{"logs":"raw"}`))
		if err != nil || ev2.Seq != 2 {
			t.Fatalf("AppendRunEvent 2: %+v err=%v", ev2, err)
		}
		if _, err := store.AppendRunEvent(ctx, "wf-ttl", "verify.passed", []byte(`{"logs":"expired"}`)); err != nil {
			t.Fatalf("AppendRunEvent ttl: %v", err)
		}

		if err := store.AppendAuthzAudit(ctx, AuthzAuditEvent{
			ID: "aud-1", DataRegion: "us-central1", PrincipalID: "alice",
			PrincipalKind: "HUMAN", CallerChannel: "WEB_INTERACTIVE",
			Action: "mission:redact", ResourceRef: "m-redact",
			Allowed: true, RuleMatched: "role:platform-admin", Reason: "ok",
		}); err != nil {
			t.Fatalf("AppendAuthzAudit: %v", err)
		}

		scope := auth.ReadScope{ReadableTeams: []string{"platform"}, AllowedRegions: []string{"us-central1"}}
		evsAfter1, err := store.ListRunEvents(ctx, scope, "wf-redact", 1, 10)
		if err != nil || len(evsAfter1) != 1 || evsAfter1[0].Seq != 2 {
			t.Fatalf("ListRunEvents(afterSeq=1) = %+v err=%v", evsAfter1, err)
		}

		// Redact by mission_id.
		res, err := store.RedactMissionContent(ctx, scope, "m-redact", "alice", "pii_leak")
		if err != nil || !res.Redacted || res.RowsAffected < 3 {
			t.Fatalf("RedactMissionContent = %+v err=%v", res, err)
		}
		got, err := store.GetRun(ctx, scope, "wf-redact")
		if err != nil {
			t.Fatalf("GetRun after redact: %v", err)
		}
		if !got.ContentRedacted || got.WaitingOn != "" || string(got.SnapshotJSON) != "{}" || got.IntentSummarySHA256 != "deadbeef" {
			t.Fatalf("unexpected post-redact run state: %+v", got)
		}
		evsAfterRedact, err := store.ListRunEvents(ctx, scope, "wf-redact", 0, 10)
		if err != nil || len(evsAfterRedact) != 2 {
			t.Fatalf("ListRunEvents after redact: %v", err)
		}
		for _, ev := range evsAfterRedact {
			if string(ev.PayloadJSON) != "{}" {
				t.Fatalf("expected scrubbed event payload, got %s", string(ev.PayloadJSON))
			}
		}

		// Purge expired content.
		purged, err := store.PurgeExpiredContent(ctx, now)
		if err != nil || purged < 2 {
			t.Fatalf("PurgeExpiredContent = %d err=%v", purged, err)
		}
		gotTTL, err := store.GetRun(ctx, scope, "wf-ttl")
		if err != nil || !gotTTL.ContentRedacted || string(gotTTL.SnapshotJSON) != "{}" || gotTTL.IntentSummarySHA256 != "cafebabe" {
			t.Fatalf("unexpected post-purge run: %+v err=%v", gotTTL, err)
		}
		// Ensure non-expired wf-redact wasn't counted again, and future run isn't touched.
		purgedAgain, err := store.PurgeExpiredContent(ctx, now)
		if err != nil || purgedAgain != 0 {
			t.Fatalf("second PurgeExpiredContent expected 0, got %d err=%v", purgedAgain, err)
		}
	})
}

func TestMemoryStoreConformance(t *testing.T) {
	runStoreConformanceTests(t, func(t *testing.T) RunIndex {
		return NewMemoryStore()
	})
}

func TestSQLiteStoreConformance(t *testing.T) {
	runStoreConformanceTests(t, func(t *testing.T) RunIndex {
		dsn := filepath.Join(t.TempDir(), "converge.db")
		s, err := NewSQLiteStore(context.Background(), dsn)
		if err != nil {
			t.Fatalf("NewSQLiteStore: %v", err)
		}
		return s
	})
}

func TestSQLiteRedactsMissionTables(t *testing.T) {
	ctx := context.Background()
	s, err := NewSQLiteStore(ctx, filepath.Join(t.TempDir(), "missions.db"))
	if err != nil {
		t.Fatalf("NewSQLiteStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	nowStr := formatSQLiteTime(time.Now().UTC())
	stmts := []string{
		`INSERT INTO missions (mission_id, data_region, team, environment, tenant_id, visibility, lane, state, tier, priority, title, target_repos, created_by, created_at, updated_at)
		 VALUES ('m-1', 'us-central1', 'platform', 'prod', 'hosp-a', 'team_scoped', 'ticket', 'DRAFT', 'tier_1_scoped', 'p1_fleet', 'Secret HIPAA title', '["org/a"]', 'alice', '` + nowStr + `', '` + nowStr + `')`,
		`INSERT INTO mission_sources (id, mission_id, kind, canonical_uri, external_revision, content_sha256, title, sanitized_summary, fetched_by, fetched_at)
		 VALUES ('src-1', 'm-1', 'doc', 'https://docs.example/1', 'v1', 'sha-src', 'Source Title', 'Raw PHI summary', 'alice', '` + nowStr + `')`,
		`INSERT INTO mission_spec_versions (mission_id, version, spec_sha256, spec_json, author_actor)
		 VALUES ('m-1', 1, 'sha-spec', '{"goal":"sensitive"}', 'alice')`,
		`INSERT INTO mission_messages (id, mission_id, seq, role, actor, body_markdown, structured_card_json, created_at)
		 VALUES ('msg-1', 'm-1', 1, 'human', 'alice', 'Patient MRN 12345', '{"card":true}', '` + nowStr + `')`,
		`INSERT INTO review_threads (id, mission_id, workflow_id, anchor_kind, anchor_ref, author_actor, body, status, created_at)
		 VALUES ('th-1', 'm-1', '', 'spec', 'line:1', 'alice', 'Sensitive review comment', 'open', '` + nowStr + `')`,
	}
	for _, q := range stmts {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			t.Fatalf("seed SQL failed: %v\n%s", err, q)
		}
	}

	// Cross-tenant redaction attempt must return ErrNotFound.
	wrongScope := auth.ReadScope{ReadableTeams: []string{"platform"}, ReadableTenants: []string{"hosp-b"}, AllowedRegions: []string{"us-central1"}}
	if _, err := s.RedactMissionContent(ctx, wrongScope, "m-1", "bob", "cross-tenant"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for wrong tenant, got %v", err)
	}

	scope := auth.ReadScope{ReadableTeams: []string{"platform"}, ReadableTenants: []string{"hosp-a"}, AllowedRegions: []string{"us-central1"}}
	res, err := s.RedactMissionContent(ctx, scope, "m-1", "alice", "cleanup")
	if err != nil || !res.Redacted || res.RowsAffected != 5 {
		t.Fatalf("unexpected redact result: %+v err=%v", res, err)
	}

	var title, specSHA, specJSON, msgBody, threadBody string
	var redacted int
	if err := s.db.QueryRowContext(ctx, "SELECT title, content_redacted FROM missions WHERE mission_id = 'm-1'").Scan(&title, &redacted); err != nil {
		t.Fatal(err)
	}
	if title != "[redacted]" || redacted != 1 {
		t.Fatalf("mission not redacted: title=%q redacted=%d", title, redacted)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT spec_sha256, spec_json FROM mission_spec_versions WHERE mission_id = 'm-1'").Scan(&specSHA, &specJSON); err != nil {
		t.Fatal(err)
	}
	if specSHA != "sha-spec" || specJSON != "{}" {
		t.Fatalf("spec redaction unexpected: sha=%q json=%q", specSHA, specJSON)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT body_markdown FROM mission_messages WHERE id = 'msg-1'").Scan(&msgBody); err != nil {
		t.Fatal(err)
	}
	if msgBody != "[redacted]" {
		t.Fatalf("message body not redacted: %q", msgBody)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT body FROM review_threads WHERE id = 'th-1'").Scan(&threadBody); err != nil {
		t.Fatal(err)
	}
	if threadBody != "[redacted]" {
		t.Fatalf("review thread not redacted: %q", threadBody)
	}
}

func TestPostgresQueryBuilders(t *testing.T) {
	scope := auth.ReadScope{
		GlobalRead:      false,
		ReadableTeams:   []string{"platform"},
		ReadableTenants: []string{"hosp-a"},
		AllowedRegions:  []string{"us-central1"},
	}
	getSQL, getArgs := BuildPostgresGetRunQuery(scope, "wf-42")
	if !strings.Contains(getSQL, "LOWER(data_region) IN ($1)") || !strings.Contains(getSQL, "tenant_id IN ($2)") || !strings.Contains(getSQL, "workflow_id = $7") {
		t.Fatalf("unexpected GetRun SQL: %s (args=%v)", getSQL, getArgs)
	}
	if len(getArgs) != 7 || getArgs[0] != "us-central1" || getArgs[1] != "hosp-a" || getArgs[6] != "wf-42" {
		t.Fatalf("unexpected GetRun args: %#v", getArgs)
	}

	countSQL, countArgs, pageSQL, pageArgs := BuildPostgresListRunsQuery(scope, ListRunsFilter{
		States:   []string{"RUNNING", "ESCALATED"},
		Team:     "platform",
		PageSize: 25,
	})
	if !strings.Contains(countSQL, "state IN ($7, $8)") || !strings.Contains(countSQL, "team = $9") || len(countArgs) != 9 {
		t.Fatalf("unexpected count SQL=%s args=%#v", countSQL, countArgs)
	}
	if !strings.Contains(pageSQL, "LIMIT $10 OFFSET $11") || len(pageArgs) != 11 || pageArgs[9] != 25 || pageArgs[10] != 0 {
		t.Fatalf("unexpected page SQL=%s args=%#v", pageSQL, pageArgs)
	}
}

func TestMemoryBrokerReplayAndLivePubSub(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	store := NewMemoryStore()
	_ = store.UpsertRun(ctx, RunRecord{WorkflowID: "wf-stream", RunID: "r1", DataRegion: "us-central1", Team: "platform", Visibility: auth.VisibilityOrgWide, State: "RUNNING"})
	ev1, err := store.AppendRunEvent(ctx, "wf-stream", "step.1", []byte(`{"n":1}`))
	if err != nil {
		t.Fatal(err)
	}
	ev2, err := store.AppendRunEvent(ctx, "wf-stream", "step.2", []byte(`{"n":2}`))
	if err != nil {
		t.Fatal(err)
	}

	broker := NewMemoryBroker(store)
	ch, unsub, err := broker.Subscribe(ctx, "wf-stream", ev1.Seq)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()

	// Should replay ev2 immediately.
	select {
	case got := <-ch:
		if got.Seq != ev2.Seq {
			t.Fatalf("expected replay seq %d, got %d", ev2.Seq, got.Seq)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for replayed event")
	}

	ev3, err := store.AppendRunEvent(ctx, "wf-stream", "step.3", []byte(`{"n":3}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := broker.Publish(ctx, "wf-stream", ev3); err != nil {
		t.Fatal(err)
	}

	select {
	case got := <-ch:
		if got.Seq != ev3.Seq {
			t.Fatalf("expected live seq %d, got %d", ev3.Seq, got.Seq)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for live event")
	}
}

type fakeListenConn struct {
	notifyCh chan *pgconn.Notification
	errAfter int
	calls    atomic.Int32
}

func (c *fakeListenConn) Exec(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

func (c *fakeListenConn) WaitForNotification(ctx context.Context) (*pgconn.Notification, error) {
	n := c.calls.Add(1)
	if c.errAfter > 0 && int(n) >= c.errAfter {
		return nil, errors.New("pgbouncer transaction pool closed LISTEN")
	}
	select {
	case notif := <-c.notifyCh:
		return notif, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *fakeListenConn) Close(_ context.Context) error { return nil }

func TestPostgresBrokerListenNotifyAndPollingFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	store := NewMemoryStore()
	_ = store.UpsertRun(ctx, RunRecord{WorkflowID: "wf-pg", RunID: "r1", DataRegion: "us-central1", Team: "platform", Visibility: auth.VisibilityOrgWide, State: "RUNNING"})

	conn := &fakeListenConn{
		notifyCh: make(chan *pgconn.Notification, 4),
		errAfter: 2, // first notification succeeds, second WaitForNotification simulates drop -> polling fallback
	}
	broker := NewPostgresBroker(store, "postgres://unused")
	broker.pollInterval = 25 * time.Millisecond
	broker.dialListen = func(_ context.Context, _ string) (ListenConn, error) {
		return conn, nil
	}
	broker.notifyExec = func(_ context.Context, wfID string) error {
		conn.notifyCh <- &pgconn.Notification{Channel: pgNotifyChannel, Payload: wfID}
		return nil
	}

	ch, unsub, err := broker.Subscribe(ctx, "wf-pg", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()

	ev1, _ := store.AppendRunEvent(ctx, "wf-pg", "notify.wake", []byte(`{"n":1}`))
	_ = broker.Publish(ctx, "wf-pg", ev1)

	select {
	case got := <-ch:
		if got.Seq != ev1.Seq {
			t.Fatalf("expected NOTIFY event seq 1, got %d", got.Seq)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for NOTIFY event")
	}

	// Second WaitForNotification errors out, so PostgresBroker falls back to polling.
	ev2, _ := store.AppendRunEvent(ctx, "wf-pg", "poll.fallback", []byte(`{"n":2}`))
	select {
	case got := <-ch:
		if got.Seq != ev2.Seq {
			t.Fatalf("expected polling fallback event seq 2, got %d", got.Seq)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for polling fallback event")
	}
}
