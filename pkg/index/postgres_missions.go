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
	"github.com/jackc/pgx/v5"
)

// UpsertMission inserts or updates a mission header record in Postgres.
func (s *PostgresStore) UpsertMission(ctx context.Context, rec MissionRecord) error {
	rec = normalizeMissionRecord(rec, s.now())
	reposRaw, err := json.Marshal(rec.TargetRepos)
	if err != nil {
		return err
	}
	var expires sql.NullTime
	if rec.ContentExpiresAt != nil && !rec.ContentExpiresAt.IsZero() {
		expires = sql.NullTime{Time: rec.ContentExpiresAt.UTC(), Valid: true}
	}
	_, err = s.pool.Exec(ctx, `
INSERT INTO missions (
  mission_id, data_region, team, environment, tenant_id, visibility, lane, state, tier, priority,
  title, target_repos, waiting_on, active_spec_version, active_spec_sha256, workflow_id, created_by,
  planning_budget_cents, planning_spend_cents, execution_spend_cents, content_redacted,
  content_expires_at, created_at, updated_at
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10,
  $11, $12::jsonb, $13, $14, $15, $16, $17,
  $18, $19, $20, $21,
  $22, $23, $24
)
ON CONFLICT (mission_id) DO UPDATE SET
  data_region = EXCLUDED.data_region,
  team = EXCLUDED.team,
  environment = EXCLUDED.environment,
  tenant_id = EXCLUDED.tenant_id,
  visibility = EXCLUDED.visibility,
  lane = EXCLUDED.lane,
  state = EXCLUDED.state,
  tier = EXCLUDED.tier,
  priority = EXCLUDED.priority,
  title = CASE WHEN missions.content_redacted THEN '[redacted]' ELSE EXCLUDED.title END,
  target_repos = EXCLUDED.target_repos,
  waiting_on = CASE WHEN missions.content_redacted THEN '' ELSE EXCLUDED.waiting_on END,
  active_spec_version = EXCLUDED.active_spec_version,
  active_spec_sha256 = EXCLUDED.active_spec_sha256,
  workflow_id = EXCLUDED.workflow_id,
  planning_budget_cents = EXCLUDED.planning_budget_cents,
  planning_spend_cents = EXCLUDED.planning_spend_cents,
  execution_spend_cents = EXCLUDED.execution_spend_cents,
  content_expires_at = COALESCE(EXCLUDED.content_expires_at, missions.content_expires_at),
  updated_at = EXCLUDED.updated_at
`,
		rec.MissionID, rec.DataRegion, rec.Team, rec.Environment, rec.TenantID, rec.Visibility,
		rec.Lane, rec.State, rec.Tier, rec.Priority, rec.Title, string(reposRaw), rec.WaitingOn,
		rec.ActiveSpecVersion, rec.ActiveSpecSHA256, rec.WorkflowID, rec.CreatedBy,
		rec.PlanningBudgetCents, rec.PlanningSpendCents, rec.ExecutionSpendCents,
		rec.ContentRedacted, expires, rec.CreatedAt, rec.UpdatedAt,
	)
	return err
}

// GetMission returns a single mission visible under scope, else ErrNotFound.
func (s *PostgresStore) GetMission(ctx context.Context, scope auth.ReadScope, missionID string) (MissionRecord, error) {
	where, args, nextArg := BuildRunScopeWhere(DialectPostgres, scope, 1)
	args = append(args, strings.TrimSpace(missionID))
	row := s.pool.QueryRow(ctx, fmt.Sprintf(`
SELECT
  mission_id, data_region, team, environment, tenant_id, visibility, lane, state, tier, priority,
  title, target_repos, waiting_on, active_spec_version, active_spec_sha256, workflow_id, created_by,
  planning_budget_cents, planning_spend_cents, execution_spend_cents, content_redacted,
  content_expires_at, created_at, updated_at
FROM missions
WHERE %s AND mission_id = $%d`, where, nextArg), args...)
	rec, err := scanPostgresMission(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return MissionRecord{}, ErrNotFound
	}
	return rec, err
}

// ListMissions returns scoped missions matching filter ordered by updated_at DESC.
func (s *PostgresStore) ListMissions(ctx context.Context, scope auth.ReadScope, filter ListMissionsFilter) (ListMissionsPage, error) {
	where, args, nextArg := BuildListMissionsWhere(DialectPostgres, scope, filter, 1)
	var total int
	if err := s.pool.QueryRow(ctx, "SELECT COUNT(*) FROM missions WHERE "+where, args...).Scan(&total); err != nil {
		return ListMissionsPage{}, err
	}
	offset := parsePageOffset(filter.PageToken)
	limit := effectivePageSize(filter.PageSize)
	qArgs := append(slices.Clone(args), limit, offset)
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
SELECT
  mission_id, data_region, team, environment, tenant_id, visibility, lane, state, tier, priority,
  title, target_repos, waiting_on, active_spec_version, active_spec_sha256, workflow_id, created_by,
  planning_budget_cents, planning_spend_cents, execution_spend_cents, content_redacted,
  content_expires_at, created_at, updated_at
FROM missions
WHERE %s
ORDER BY updated_at DESC, mission_id DESC
LIMIT $%d OFFSET $%d`, where, nextArg, nextArg+1), qArgs...)
	if err != nil {
		return ListMissionsPage{}, err
	}
	defer rows.Close()

	var out []MissionRecord
	for rows.Next() {
		rec, err := scanPostgresMission(rows)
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

func scanPostgresMission(s rowScanner) (MissionRecord, error) {
	var rec MissionRecord
	var reposRaw []byte
	var expires sql.NullTime
	if err := s.Scan(
		&rec.MissionID, &rec.DataRegion, &rec.Team, &rec.Environment, &rec.TenantID, &rec.Visibility,
		&rec.Lane, &rec.State, &rec.Tier, &rec.Priority, &rec.Title, &reposRaw, &rec.WaitingOn,
		&rec.ActiveSpecVersion, &rec.ActiveSpecSHA256, &rec.WorkflowID, &rec.CreatedBy,
		&rec.PlanningBudgetCents, &rec.PlanningSpendCents, &rec.ExecutionSpendCents,
		&rec.ContentRedacted, &expires, &rec.CreatedAt, &rec.UpdatedAt,
	); err != nil {
		return MissionRecord{}, err
	}
	_ = json.Unmarshal(reposRaw, &rec.TargetRepos)
	if expires.Valid {
		t := expires.Time.UTC()
		rec.ContentExpiresAt = &t
	}
	rec.CreatedAt = rec.CreatedAt.UTC()
	rec.UpdatedAt = rec.UpdatedAt.UTC()
	return rec, nil
}

// UpsertMissionSource inserts or updates an attached source snapshot for a mission in Postgres.
func (s *PostgresStore) UpsertMissionSource(ctx context.Context, src MissionSourceRecord) error {
	src.MissionID = strings.TrimSpace(src.MissionID)
	var redacted bool
	err := s.pool.QueryRow(ctx, "SELECT content_redacted FROM missions WHERE mission_id = $1", src.MissionID).Scan(&redacted)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if redacted {
		return ErrContentRedacted
	}
	if src.FetchedAt.IsZero() {
		src.FetchedAt = s.now()
	}
	tag, err := s.pool.Exec(ctx, `
INSERT INTO mission_sources (
  id, mission_id, kind, canonical_uri, external_revision, content_sha256,
  title, sanitized_summary, artifact_id, drift_detected, fetched_by, fetched_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
ON CONFLICT (id) DO UPDATE SET
  canonical_uri = EXCLUDED.canonical_uri,
  external_revision = EXCLUDED.external_revision,
  content_sha256 = EXCLUDED.content_sha256,
  title = EXCLUDED.title,
  sanitized_summary = EXCLUDED.sanitized_summary,
  artifact_id = EXCLUDED.artifact_id,
  drift_detected = EXCLUDED.drift_detected,
  fetched_by = EXCLUDED.fetched_by,
  fetched_at = EXCLUDED.fetched_at
WHERE mission_sources.mission_id = EXCLUDED.mission_id
`,
		src.ID, src.MissionID, src.Kind, src.CanonicalURI, src.ExternalRevision, src.ContentSHA256,
		src.Title, src.SanitizedSummary, src.ArtifactID, src.DriftDetected,
		src.FetchedBy, src.FetchedAt.UTC(),
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

// ListMissionSources returns attached sources if mission is visible under scope.
func (s *PostgresStore) ListMissionSources(ctx context.Context, scope auth.ReadScope, missionID string) ([]MissionSourceRecord, error) {
	if _, err := s.GetMission(ctx, scope, missionID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, mission_id, kind, canonical_uri, external_revision, content_sha256,
       title, sanitized_summary, artifact_id, drift_detected, fetched_by, fetched_at
FROM mission_sources
WHERE mission_id = $1
ORDER BY fetched_at ASC, id ASC`, strings.TrimSpace(missionID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MissionSourceRecord
	for rows.Next() {
		var src MissionSourceRecord
		if err := rows.Scan(
			&src.ID, &src.MissionID, &src.Kind, &src.CanonicalURI, &src.ExternalRevision,
			&src.ContentSHA256, &src.Title, &src.SanitizedSummary, &src.ArtifactID,
			&src.DriftDetected, &src.FetchedBy, &src.FetchedAt,
		); err != nil {
			return nil, err
		}
		src.FetchedAt = src.FetchedAt.UTC()
		out = append(out, src)
	}
	return out, rows.Err()
}

// SaveSpecVersion persists or updates a spec version snapshot in Postgres.
func (s *PostgresStore) SaveSpecVersion(ctx context.Context, spec MissionSpecVersionRecord) error {
	spec.MissionID = strings.TrimSpace(spec.MissionID)
	var redacted bool
	err := s.pool.QueryRow(ctx, "SELECT content_redacted FROM missions WHERE mission_id = $1", spec.MissionID).Scan(&redacted)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if redacted {
		return ErrContentRedacted
	}
	if len(spec.SpecJSON) == 0 {
		spec.SpecJSON = []byte("{}")
	}
	var approvedAt sql.NullTime
	if spec.ApprovedAt != nil && !spec.ApprovedAt.IsZero() {
		approvedAt = sql.NullTime{Time: spec.ApprovedAt.UTC(), Valid: true}
	}
	_, err = s.pool.Exec(ctx, `
INSERT INTO mission_spec_versions (
  mission_id, version, spec_sha256, spec_json, author_actor, approved_by, approved_at
) VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7)
ON CONFLICT (mission_id, version) DO UPDATE SET
  spec_sha256 = EXCLUDED.spec_sha256,
  spec_json = EXCLUDED.spec_json,
  approved_by = EXCLUDED.approved_by,
  approved_at = EXCLUDED.approved_at
`,
		spec.MissionID, spec.Version, spec.SpecSHA256, string(spec.SpecJSON),
		spec.AuthorActor, spec.ApprovedBy, approvedAt,
	)
	return err
}

// ListSpecVersions lists all spec versions for a scoped mission ordered by version ASC.
func (s *PostgresStore) ListSpecVersions(ctx context.Context, scope auth.ReadScope, missionID string) ([]MissionSpecVersionRecord, error) {
	if _, err := s.GetMission(ctx, scope, missionID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
SELECT mission_id, version, spec_sha256, spec_json, author_actor, approved_by, approved_at
FROM mission_spec_versions
WHERE mission_id = $1
ORDER BY version ASC`, strings.TrimSpace(missionID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MissionSpecVersionRecord
	for rows.Next() {
		var sp MissionSpecVersionRecord
		var approved sql.NullTime
		if err := rows.Scan(
			&sp.MissionID, &sp.Version, &sp.SpecSHA256, &sp.SpecJSON,
			&sp.AuthorActor, &sp.ApprovedBy, &approved,
		); err != nil {
			return nil, err
		}
		if approved.Valid {
			t := approved.Time.UTC()
			sp.ApprovedAt = &t
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

// AppendMissionMessage atomically assigns the next per-mission sequence number in Postgres.
func (s *PostgresStore) AppendMissionMessage(ctx context.Context, msg MissionMessageRecord) (MissionMessageRecord, error) {
	msg.MissionID = strings.TrimSpace(msg.MissionID)
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = s.now()
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MissionMessageRecord{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var redacted bool
	err = tx.QueryRow(ctx, "SELECT content_redacted FROM missions WHERE mission_id = $1", msg.MissionID).Scan(&redacted)
	if errors.Is(err, pgx.ErrNoRows) {
		return MissionMessageRecord{}, ErrNotFound
	}
	if err != nil {
		return MissionMessageRecord{}, err
	}
	if redacted {
		return MissionMessageRecord{}, ErrContentRedacted
	}

	var maxSeq sql.NullInt64
	if err := tx.QueryRow(ctx, "SELECT MAX(seq) FROM mission_messages WHERE mission_id = $1", msg.MissionID).Scan(&maxSeq); err != nil {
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
	if _, err := tx.Exec(ctx, `
INSERT INTO mission_messages (
  id, mission_id, seq, role, actor, body_markdown, structured_card_json, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8)`,
		msg.ID, msg.MissionID, msg.Seq, msg.Role, msg.Actor, msg.BodyMarkdown, cardArg, msg.CreatedAt.UTC(),
	); err != nil {
		return MissionMessageRecord{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return MissionMessageRecord{}, err
	}
	return msg, nil
}

// ListMissionMessages returns mission timeline messages with seq > afterSeq if visible under scope.
func (s *PostgresStore) ListMissionMessages(ctx context.Context, scope auth.ReadScope, missionID string, afterSeq int64, limit int) ([]MissionMessageRecord, error) {
	if _, err := s.GetMission(ctx, scope, missionID); err != nil {
		return nil, err
	}
	limit = effectivePageSize(limit)
	rows, err := s.pool.Query(ctx, `
SELECT id, mission_id, seq, role, actor, body_markdown, structured_card_json, created_at
FROM mission_messages
WHERE mission_id = $1 AND seq > $2
ORDER BY seq ASC
LIMIT $3`, strings.TrimSpace(missionID), afterSeq, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MissionMessageRecord
	for rows.Next() {
		var m MissionMessageRecord
		var cardRaw []byte
		if err := rows.Scan(&m.ID, &m.MissionID, &m.Seq, &m.Role, &m.Actor, &m.BodyMarkdown, &cardRaw, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.StructuredCardJSON = cardRaw
		m.CreatedAt = m.CreatedAt.UTC()
		out = append(out, m)
	}
	return out, rows.Err()
}

// UpsertReviewThread stores or updates an anchored review thread on a mission in Postgres.
func (s *PostgresStore) UpsertReviewThread(ctx context.Context, thread ReviewThreadRecord) error {
	thread.MissionID = strings.TrimSpace(thread.MissionID)
	var redacted bool
	err := s.pool.QueryRow(ctx, "SELECT content_redacted FROM missions WHERE mission_id = $1", thread.MissionID).Scan(&redacted)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if redacted {
		return ErrContentRedacted
	}
	if thread.CreatedAt.IsZero() {
		thread.CreatedAt = s.now()
	}
	if strings.TrimSpace(thread.Status) == "" {
		thread.Status = "open"
	}
	tag, err := s.pool.Exec(ctx, `
INSERT INTO review_threads (
  id, mission_id, workflow_id, anchor_kind, anchor_ref, author_actor, body, status, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (id) DO UPDATE SET
  workflow_id = EXCLUDED.workflow_id,
  body = EXCLUDED.body,
  status = EXCLUDED.status
WHERE review_threads.mission_id = EXCLUDED.mission_id
`,
		thread.ID, thread.MissionID, thread.WorkflowID, thread.AnchorKind,
		thread.AnchorRef, thread.AuthorActor, thread.Body, thread.Status, thread.CreatedAt.UTC(),
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

// ListReviewThreads returns anchored review threads for a mission visible under scope.
func (s *PostgresStore) ListReviewThreads(ctx context.Context, scope auth.ReadScope, missionID string) ([]ReviewThreadRecord, error) {
	if _, err := s.GetMission(ctx, scope, missionID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, mission_id, workflow_id, anchor_kind, anchor_ref, author_actor, body, status, created_at
FROM review_threads
WHERE mission_id = $1
ORDER BY created_at ASC, id ASC`, strings.TrimSpace(missionID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReviewThreadRecord
	for rows.Next() {
		var th ReviewThreadRecord
		if err := rows.Scan(
			&th.ID, &th.MissionID, &th.WorkflowID, &th.AnchorKind,
			&th.AnchorRef, &th.AuthorActor, &th.Body, &th.Status, &th.CreatedAt,
		); err != nil {
			return nil, err
		}
		th.CreatedAt = th.CreatedAt.UTC()
		out = append(out, th)
	}
	return out, rows.Err()
}

// SaveTemplate saves or updates a Converge Studio starter template in Postgres.
func (s *PostgresStore) SaveTemplate(ctx context.Context, tpl MissionTemplateRecord) error {
	if tpl.UpdatedAt.IsZero() {
		tpl.UpdatedAt = s.now()
	}
	reposRaw, err := json.Marshal(tpl.TargetRepos)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
INSERT INTO mission_templates (
  id, name, description, lane, default_tier, prompt_template, target_repos, created_by, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, $9)
ON CONFLICT (id) DO UPDATE SET
  name = EXCLUDED.name,
  description = EXCLUDED.description,
  lane = EXCLUDED.lane,
  default_tier = EXCLUDED.default_tier,
  prompt_template = EXCLUDED.prompt_template,
  target_repos = EXCLUDED.target_repos,
  created_by = EXCLUDED.created_by,
  updated_at = EXCLUDED.updated_at
`,
		tpl.ID, tpl.Name, tpl.Description, tpl.Lane, tpl.DefaultTier,
		tpl.PromptTemplate, string(reposRaw), tpl.CreatedBy, tpl.UpdatedAt.UTC(),
	)
	return err
}

// ListTemplates returns all saved mission templates sorted by name ASC.
func (s *PostgresStore) ListTemplates(ctx context.Context) ([]MissionTemplateRecord, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id, name, description, lane, default_tier, prompt_template, target_repos, created_by, updated_at
FROM mission_templates
ORDER BY name ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MissionTemplateRecord
	for rows.Next() {
		var tpl MissionTemplateRecord
		var reposRaw []byte
		if err := rows.Scan(
			&tpl.ID, &tpl.Name, &tpl.Description, &tpl.Lane, &tpl.DefaultTier,
			&tpl.PromptTemplate, &reposRaw, &tpl.CreatedBy, &tpl.UpdatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(reposRaw, &tpl.TargetRepos)
		tpl.UpdatedAt = tpl.UpdatedAt.UTC()
		out = append(out, tpl)
	}
	return out, rows.Err()
}
