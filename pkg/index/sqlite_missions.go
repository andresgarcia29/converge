package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/divergedev/converge/pkg/auth"
)

// UpsertMission inserts or updates a mission header record in SQLite.
func (s *SQLiteStore) UpsertMission(ctx context.Context, rec MissionRecord) error {
	rec = normalizeMissionRecord(rec, s.now())
	reposRaw, err := json.Marshal(rec.TargetRepos)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO missions (
  mission_id, data_region, team, environment, tenant_id, visibility, lane, state, tier, priority,
  title, target_repos, waiting_on, active_spec_version, active_spec_sha256, workflow_id, created_by,
  planning_budget_cents, planning_spend_cents, execution_spend_cents, content_redacted,
  content_expires_at, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(mission_id) DO UPDATE SET
  data_region = excluded.data_region,
  team = excluded.team,
  environment = excluded.environment,
  tenant_id = excluded.tenant_id,
  visibility = excluded.visibility,
  lane = excluded.lane,
  state = excluded.state,
  tier = excluded.tier,
  priority = excluded.priority,
  title = CASE WHEN missions.content_redacted = 1 THEN '[redacted]' ELSE excluded.title END,
  target_repos = excluded.target_repos,
  waiting_on = CASE WHEN missions.content_redacted = 1 THEN '' ELSE excluded.waiting_on END,
  active_spec_version = excluded.active_spec_version,
  active_spec_sha256 = excluded.active_spec_sha256,
  workflow_id = excluded.workflow_id,
  planning_budget_cents = excluded.planning_budget_cents,
  planning_spend_cents = excluded.planning_spend_cents,
  execution_spend_cents = excluded.execution_spend_cents,
  content_expires_at = COALESCE(excluded.content_expires_at, missions.content_expires_at),
  updated_at = excluded.updated_at
`,
		rec.MissionID, rec.DataRegion, rec.Team, rec.Environment, rec.TenantID, rec.Visibility,
		rec.Lane, rec.State, rec.Tier, rec.Priority, rec.Title, string(reposRaw), rec.WaitingOn,
		rec.ActiveSpecVersion, rec.ActiveSpecSHA256, rec.WorkflowID, rec.CreatedBy,
		rec.PlanningBudgetCents, rec.PlanningSpendCents, rec.ExecutionSpendCents,
		boolToInt(rec.ContentRedacted), formatSQLiteNullTime(rec.ContentExpiresAt),
		formatSQLiteTime(rec.CreatedAt), formatSQLiteTime(rec.UpdatedAt),
	)
	return err
}

// GetMission returns a single mission visible under scope, else ErrNotFound.
func (s *SQLiteStore) GetMission(ctx context.Context, scope auth.ReadScope, missionID string) (MissionRecord, error) {
	where, args, _ := BuildRunScopeWhere(DialectSQLite, scope, 1)
	args = append(args, strings.TrimSpace(missionID))
	row := s.db.QueryRowContext(ctx, `
SELECT
  mission_id, data_region, team, environment, tenant_id, visibility, lane, state, tier, priority,
  title, target_repos, waiting_on, active_spec_version, active_spec_sha256, workflow_id, created_by,
  planning_budget_cents, planning_spend_cents, execution_spend_cents, content_redacted,
  content_expires_at, created_at, updated_at
FROM missions
WHERE `+where+` AND mission_id = ?`, args...)
	rec, err := scanSQLiteMission(row)
	if errors.Is(err, sql.ErrNoRows) {
		return MissionRecord{}, ErrNotFound
	}
	return rec, err
}

// ListMissions returns scoped missions matching filter ordered by updated_at DESC.
func (s *SQLiteStore) ListMissions(ctx context.Context, scope auth.ReadScope, filter ListMissionsFilter) (ListMissionsPage, error) {
	where, args, _ := BuildListMissionsWhere(DialectSQLite, scope, filter, 1)
	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM missions WHERE "+where, args...).Scan(&total); err != nil {
		return ListMissionsPage{}, err
	}
	offset := parsePageOffset(filter.PageToken)
	limit := effectivePageSize(filter.PageSize)
	qArgs := append(slices.Clone(args), limit, offset)
	rows, err := s.db.QueryContext(ctx, `
SELECT
  mission_id, data_region, team, environment, tenant_id, visibility, lane, state, tier, priority,
  title, target_repos, waiting_on, active_spec_version, active_spec_sha256, workflow_id, created_by,
  planning_budget_cents, planning_spend_cents, execution_spend_cents, content_redacted,
  content_expires_at, created_at, updated_at
FROM missions
WHERE `+where+`
ORDER BY updated_at DESC, mission_id DESC
LIMIT ? OFFSET ?`, qArgs...)
	if err != nil {
		return ListMissionsPage{}, err
	}
	defer func() { _ = rows.Close() }()

	var out []MissionRecord
	for rows.Next() {
		rec, err := scanSQLiteMission(rows)
		if err != nil {
			return ListMissionsPage{}, err
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return ListMissionsPage{}, err
	}
	var next string
	if offset+len(out) < total {
		next = fmt.Sprintf("%d", offset+len(out))
	}
	return ListMissionsPage{Missions: out, NextPageToken: next, TotalCount: total}, nil
}

func scanSQLiteMission(s rowScanner) (MissionRecord, error) {
	var rec MissionRecord
	var reposRaw string
	var redacted int
	var expiresRaw sql.NullString
	var createdRaw, updatedRaw string
	if err := s.Scan(
		&rec.MissionID, &rec.DataRegion, &rec.Team, &rec.Environment, &rec.TenantID, &rec.Visibility,
		&rec.Lane, &rec.State, &rec.Tier, &rec.Priority, &rec.Title, &reposRaw, &rec.WaitingOn,
		&rec.ActiveSpecVersion, &rec.ActiveSpecSHA256, &rec.WorkflowID, &rec.CreatedBy,
		&rec.PlanningBudgetCents, &rec.PlanningSpendCents, &rec.ExecutionSpendCents,
		&redacted, &expiresRaw, &createdRaw, &updatedRaw,
	); err != nil {
		return MissionRecord{}, err
	}
	_ = json.Unmarshal([]byte(reposRaw), &rec.TargetRepos)
	rec.ContentRedacted = redacted != 0
	if expiresRaw.Valid && strings.TrimSpace(expiresRaw.String) != "" {
		t := parseSQLiteTime(expiresRaw.String)
		rec.ContentExpiresAt = &t
	}
	rec.CreatedAt = parseSQLiteTime(createdRaw)
	rec.UpdatedAt = parseSQLiteTime(updatedRaw)
	return rec, nil
}

// UpsertMissionSource inserts or updates an attached source snapshot for a mission.
func (s *SQLiteStore) UpsertMissionSource(ctx context.Context, src MissionSourceRecord) error {
	src.MissionID = strings.TrimSpace(src.MissionID)
	var redacted int
	err := s.db.QueryRowContext(ctx, "SELECT content_redacted FROM missions WHERE mission_id = ?", src.MissionID).Scan(&redacted)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if redacted != 0 {
		return ErrContentRedacted
	}
	if src.FetchedAt.IsZero() {
		src.FetchedAt = s.now()
	}
	res, err := s.db.ExecContext(ctx, `
INSERT INTO mission_sources (
  id, mission_id, kind, canonical_uri, external_revision, content_sha256,
  title, sanitized_summary, artifact_id, drift_detected, fetched_by, fetched_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  canonical_uri = excluded.canonical_uri,
  external_revision = excluded.external_revision,
  content_sha256 = excluded.content_sha256,
  title = excluded.title,
  sanitized_summary = excluded.sanitized_summary,
  artifact_id = excluded.artifact_id,
  drift_detected = excluded.drift_detected,
  fetched_by = excluded.fetched_by,
  fetched_at = excluded.fetched_at
WHERE mission_sources.mission_id = excluded.mission_id
`,
		src.ID, src.MissionID, src.Kind, src.CanonicalURI, src.ExternalRevision, src.ContentSHA256,
		src.Title, src.SanitizedSummary, src.ArtifactID, boolToInt(src.DriftDetected),
		src.FetchedBy, formatSQLiteTime(src.FetchedAt),
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrConflict
	}
	return nil
}

// ListMissionSources returns attached sources if mission is visible under scope.
func (s *SQLiteStore) ListMissionSources(ctx context.Context, scope auth.ReadScope, missionID string) ([]MissionSourceRecord, error) {
	if _, err := s.GetMission(ctx, scope, missionID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, mission_id, kind, canonical_uri, external_revision, content_sha256,
       title, sanitized_summary, artifact_id, drift_detected, fetched_by, fetched_at
FROM mission_sources
WHERE mission_id = ?
ORDER BY fetched_at ASC, id ASC`, strings.TrimSpace(missionID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []MissionSourceRecord
	for rows.Next() {
		var src MissionSourceRecord
		var drift int
		var fetchedRaw string
		if err := rows.Scan(
			&src.ID, &src.MissionID, &src.Kind, &src.CanonicalURI, &src.ExternalRevision,
			&src.ContentSHA256, &src.Title, &src.SanitizedSummary, &src.ArtifactID,
			&drift, &src.FetchedBy, &fetchedRaw,
		); err != nil {
			return nil, err
		}
		src.DriftDetected = drift != 0
		src.FetchedAt = parseSQLiteTime(fetchedRaw)
		out = append(out, src)
	}
	return out, rows.Err()
}

// SaveSpecVersion persists or updates a spec version snapshot.
func (s *SQLiteStore) SaveSpecVersion(ctx context.Context, spec MissionSpecVersionRecord) error {
	spec.MissionID = strings.TrimSpace(spec.MissionID)
	var redacted int
	err := s.db.QueryRowContext(ctx, "SELECT content_redacted FROM missions WHERE mission_id = ?", spec.MissionID).Scan(&redacted)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if redacted != 0 {
		return ErrContentRedacted
	}
	if len(spec.SpecJSON) == 0 {
		spec.SpecJSON = []byte("{}")
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO mission_spec_versions (
  mission_id, version, spec_sha256, spec_json, author_actor, approved_by, approved_at
) VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(mission_id, version) DO UPDATE SET
  spec_sha256 = excluded.spec_sha256,
  spec_json = excluded.spec_json,
  approved_by = excluded.approved_by,
  approved_at = excluded.approved_at
`,
		spec.MissionID, spec.Version, spec.SpecSHA256, string(spec.SpecJSON),
		spec.AuthorActor, spec.ApprovedBy, formatSQLiteNullTime(spec.ApprovedAt),
	)
	return err
}

// ListSpecVersions lists all spec versions for a scoped mission ordered by version ASC.
func (s *SQLiteStore) ListSpecVersions(ctx context.Context, scope auth.ReadScope, missionID string) ([]MissionSpecVersionRecord, error) {
	if _, err := s.GetMission(ctx, scope, missionID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT mission_id, version, spec_sha256, spec_json, author_actor, approved_by, approved_at
FROM mission_spec_versions
WHERE mission_id = ?
ORDER BY version ASC`, strings.TrimSpace(missionID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []MissionSpecVersionRecord
	for rows.Next() {
		var sp MissionSpecVersionRecord
		var jsonRaw string
		var approvedRaw sql.NullString
		if err := rows.Scan(
			&sp.MissionID, &sp.Version, &sp.SpecSHA256, &jsonRaw,
			&sp.AuthorActor, &sp.ApprovedBy, &approvedRaw,
		); err != nil {
			return nil, err
		}
		sp.SpecJSON = []byte(jsonRaw)
		if approvedRaw.Valid && strings.TrimSpace(approvedRaw.String) != "" {
			t := parseSQLiteTime(approvedRaw.String)
			sp.ApprovedAt = &t
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

// AppendMissionMessage atomically assigns the next per-mission sequence number and stores the message.
func (s *SQLiteStore) AppendMissionMessage(ctx context.Context, msg MissionMessageRecord) (MissionMessageRecord, error) {
	msg.MissionID = strings.TrimSpace(msg.MissionID)
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = s.now()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return MissionMessageRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var redacted int
	err = tx.QueryRowContext(ctx, "SELECT content_redacted FROM missions WHERE mission_id = ?", msg.MissionID).Scan(&redacted)
	if errors.Is(err, sql.ErrNoRows) {
		return MissionMessageRecord{}, ErrNotFound
	}
	if err != nil {
		return MissionMessageRecord{}, err
	}
	if redacted != 0 {
		return MissionMessageRecord{}, ErrContentRedacted
	}

	var maxSeq sql.NullInt64
	if err := tx.QueryRowContext(ctx, "SELECT MAX(seq) FROM mission_messages WHERE mission_id = ?", msg.MissionID).Scan(&maxSeq); err != nil {
		return MissionMessageRecord{}, err
	}
	msg.Seq = maxSeq.Int64 + 1
	if strings.TrimSpace(msg.ID) == "" {
		msg.ID = fmt.Sprintf("%s-msg-%d", msg.MissionID, msg.Seq)
	}
	var cardArg sql.NullString
	if len(msg.StructuredCardJSON) > 0 {
		cardArg = sql.NullString{String: string(msg.StructuredCardJSON), Valid: true}
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO mission_messages (
  id, mission_id, seq, role, actor, body_markdown, structured_card_json, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		msg.ID, msg.MissionID, msg.Seq, msg.Role, msg.Actor, msg.BodyMarkdown, cardArg, formatSQLiteTime(msg.CreatedAt),
	); err != nil {
		return MissionMessageRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return MissionMessageRecord{}, err
	}
	return msg, nil
}

// ListMissionMessages returns mission timeline messages with seq > afterSeq if visible under scope.
func (s *SQLiteStore) ListMissionMessages(ctx context.Context, scope auth.ReadScope, missionID string, afterSeq int64, limit int) ([]MissionMessageRecord, error) {
	if _, err := s.GetMission(ctx, scope, missionID); err != nil {
		return nil, err
	}
	limit = effectivePageSize(limit)
	rows, err := s.db.QueryContext(ctx, `
SELECT id, mission_id, seq, role, actor, body_markdown, structured_card_json, created_at
FROM mission_messages
WHERE mission_id = ? AND seq > ?
ORDER BY seq ASC
LIMIT ?`, strings.TrimSpace(missionID), afterSeq, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []MissionMessageRecord
	for rows.Next() {
		var m MissionMessageRecord
		var cardRaw sql.NullString
		var createdRaw string
		if err := rows.Scan(&m.ID, &m.MissionID, &m.Seq, &m.Role, &m.Actor, &m.BodyMarkdown, &cardRaw, &createdRaw); err != nil {
			return nil, err
		}
		if cardRaw.Valid {
			m.StructuredCardJSON = []byte(cardRaw.String)
		}
		m.CreatedAt = parseSQLiteTime(createdRaw)
		out = append(out, m)
	}
	return out, rows.Err()
}

// UpsertReviewThread stores or updates an anchored review thread on a mission.
func (s *SQLiteStore) UpsertReviewThread(ctx context.Context, thread ReviewThreadRecord) error {
	thread.MissionID = strings.TrimSpace(thread.MissionID)
	var redacted int
	err := s.db.QueryRowContext(ctx, "SELECT content_redacted FROM missions WHERE mission_id = ?", thread.MissionID).Scan(&redacted)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if redacted != 0 {
		return ErrContentRedacted
	}
	if thread.CreatedAt.IsZero() {
		thread.CreatedAt = s.now()
	}
	if strings.TrimSpace(thread.Status) == "" {
		thread.Status = "open"
	}
	res, err := s.db.ExecContext(ctx, `
INSERT INTO review_threads (
  id, mission_id, workflow_id, anchor_kind, anchor_ref, author_actor, body, status, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  workflow_id = excluded.workflow_id,
  body = excluded.body,
  status = excluded.status
WHERE review_threads.mission_id = excluded.mission_id
`,
		thread.ID, thread.MissionID, thread.WorkflowID, thread.AnchorKind,
		thread.AnchorRef, thread.AuthorActor, thread.Body, thread.Status, formatSQLiteTime(thread.CreatedAt),
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrConflict
	}
	return nil
}

// ListReviewThreads returns anchored review threads for a mission visible under scope.
func (s *SQLiteStore) ListReviewThreads(ctx context.Context, scope auth.ReadScope, missionID string) ([]ReviewThreadRecord, error) {
	if _, err := s.GetMission(ctx, scope, missionID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, mission_id, workflow_id, anchor_kind, anchor_ref, author_actor, body, status, created_at
FROM review_threads
WHERE mission_id = ?
ORDER BY created_at ASC, id ASC`, strings.TrimSpace(missionID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ReviewThreadRecord
	for rows.Next() {
		var th ReviewThreadRecord
		var createdRaw string
		if err := rows.Scan(
			&th.ID, &th.MissionID, &th.WorkflowID, &th.AnchorKind,
			&th.AnchorRef, &th.AuthorActor, &th.Body, &th.Status, &createdRaw,
		); err != nil {
			return nil, err
		}
		th.CreatedAt = parseSQLiteTime(createdRaw)
		out = append(out, th)
	}
	return out, rows.Err()
}

// SaveTemplate saves or updates a Converge Studio starter template.
func (s *SQLiteStore) SaveTemplate(ctx context.Context, tpl MissionTemplateRecord) error {
	if tpl.UpdatedAt.IsZero() {
		tpl.UpdatedAt = s.now()
	}
	reposRaw, err := json.Marshal(tpl.TargetRepos)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO mission_templates (
  id, name, description, lane, default_tier, prompt_template, target_repos, created_by, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  name = excluded.name,
  description = excluded.description,
  lane = excluded.lane,
  default_tier = excluded.default_tier,
  prompt_template = excluded.prompt_template,
  target_repos = excluded.target_repos,
  created_by = excluded.created_by,
  updated_at = excluded.updated_at
`,
		tpl.ID, tpl.Name, tpl.Description, tpl.Lane, tpl.DefaultTier,
		tpl.PromptTemplate, string(reposRaw), tpl.CreatedBy, formatSQLiteTime(tpl.UpdatedAt),
	)
	return err
}

// ListTemplates returns all saved mission templates sorted by name ASC.
func (s *SQLiteStore) ListTemplates(ctx context.Context) ([]MissionTemplateRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, name, description, lane, default_tier, prompt_template, target_repos, created_by, updated_at
FROM mission_templates
ORDER BY name ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []MissionTemplateRecord
	for rows.Next() {
		var tpl MissionTemplateRecord
		var reposRaw, updatedRaw string
		if err := rows.Scan(
			&tpl.ID, &tpl.Name, &tpl.Description, &tpl.Lane, &tpl.DefaultTier,
			&tpl.PromptTemplate, &reposRaw, &tpl.CreatedBy, &updatedRaw,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(reposRaw), &tpl.TargetRepos)
		tpl.UpdatedAt = parseSQLiteTime(updatedRaw)
		out = append(out, tpl)
	}
	return out, rows.Err()
}
