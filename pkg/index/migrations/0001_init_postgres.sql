-- Class A/B Hybrid Schema for Converge Studio & Factory Control Plane (PostgreSQL)

CREATE TABLE IF NOT EXISTS missions (
  mission_id                TEXT PRIMARY KEY,
  data_region               TEXT NOT NULL,
  team                      TEXT NOT NULL,
  environment               TEXT NOT NULL DEFAULT 'dev',
  tenant_id                 TEXT NOT NULL DEFAULT '',
  visibility                TEXT NOT NULL CHECK (visibility IN ('org_wide','team_scoped','restricted')),
  lane                      TEXT NOT NULL,
  state                     TEXT NOT NULL,
  tier                      TEXT NOT NULL,
  priority                  TEXT NOT NULL,
  title                     TEXT NOT NULL,
  target_repos              JSONB NOT NULL,
  waiting_on                TEXT NOT NULL DEFAULT '',
  active_spec_version       INTEGER NOT NULL DEFAULT 0,
  active_spec_sha256        TEXT NOT NULL DEFAULT '',
  workflow_id               TEXT NOT NULL DEFAULT '',
  created_by                TEXT NOT NULL,
  planning_budget_cents     INTEGER NOT NULL DEFAULT 0,
  planning_spend_cents      INTEGER NOT NULL DEFAULT 0,
  execution_spend_cents     INTEGER NOT NULL DEFAULT 0,
  content_redacted          BOOLEAN NOT NULL DEFAULT FALSE,
  content_expires_at        TIMESTAMPTZ,
  created_at                TIMESTAMPTZ NOT NULL,
  updated_at                TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_missions_scope ON missions (data_region, tenant_id, team, state, updated_at DESC);

CREATE TABLE IF NOT EXISTS mission_sources (
  id                        TEXT PRIMARY KEY,
  mission_id                TEXT NOT NULL REFERENCES missions(mission_id) ON DELETE CASCADE,
  kind                      TEXT NOT NULL,
  canonical_uri             TEXT NOT NULL,
  external_revision         TEXT NOT NULL,
  content_sha256            TEXT NOT NULL,
  title                     TEXT NOT NULL,
  sanitized_summary         TEXT NOT NULL,
  artifact_id               TEXT NOT NULL DEFAULT '',
  drift_detected            BOOLEAN NOT NULL DEFAULT FALSE,
  fetched_by                TEXT NOT NULL,
  fetched_at                TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS mission_spec_versions (
  mission_id                TEXT NOT NULL REFERENCES missions(mission_id) ON DELETE CASCADE,
  version                   INTEGER NOT NULL,
  spec_sha256               TEXT NOT NULL,
  spec_json                 JSONB NOT NULL,
  author_actor              TEXT NOT NULL,
  approved_by               TEXT NOT NULL DEFAULT '',
  approved_at               TIMESTAMPTZ,
  PRIMARY KEY (mission_id, version)
);

CREATE TABLE IF NOT EXISTS mission_messages (
  id                        TEXT PRIMARY KEY,
  mission_id                TEXT NOT NULL REFERENCES missions(mission_id) ON DELETE CASCADE,
  seq                       BIGINT NOT NULL,
  role                      TEXT NOT NULL CHECK (role IN ('human','planner','system')),
  actor                     TEXT NOT NULL,
  body_markdown             TEXT NOT NULL,
  structured_card_json      JSONB,
  created_at                TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_mission_messages_seq ON mission_messages (mission_id, seq);

CREATE TABLE IF NOT EXISTS runs (
  workflow_id               TEXT PRIMARY KEY,
  mission_id                TEXT NOT NULL DEFAULT '',
  run_id                    TEXT NOT NULL,
  kind                      TEXT NOT NULL,
  data_region               TEXT NOT NULL,
  team                      TEXT NOT NULL,
  environment               TEXT NOT NULL DEFAULT 'dev',
  tenant_id                 TEXT NOT NULL DEFAULT '',
  repo_path                 TEXT NOT NULL,
  visibility                TEXT NOT NULL,
  tier                      TEXT NOT NULL,
  priority                  TEXT NOT NULL,
  state                     TEXT NOT NULL,
  outcome                   TEXT NOT NULL DEFAULT '',
  active_step               TEXT NOT NULL DEFAULT '',
  reason_code               TEXT NOT NULL DEFAULT '',
  attempts                  INTEGER NOT NULL DEFAULT 0,
  max_attempts              INTEGER NOT NULL DEFAULT 0,
  change_id                 TEXT NOT NULL DEFAULT '',
  change_url                TEXT NOT NULL DEFAULT '',
  preview_url               TEXT NOT NULL DEFAULT '',
  head_sha                  TEXT NOT NULL DEFAULT '',
  ci_source_sha             TEXT NOT NULL DEFAULT '',
  codemod_only              BOOLEAN NOT NULL DEFAULT FALSE,
  touched_protected_paths   BOOLEAN NOT NULL DEFAULT FALSE,
  merge_confidence          INTEGER NOT NULL DEFAULT 0,
  spend_cents_usd           INTEGER NOT NULL DEFAULT 0,
  budget_limit_cents_usd    INTEGER NOT NULL DEFAULT 0,
  waiting_on                TEXT NOT NULL DEFAULT '',
  actor                     TEXT NOT NULL DEFAULT '',
  intent_summary_sha256     TEXT NOT NULL DEFAULT '',
  snapshot_json             JSONB NOT NULL,
  content_redacted          BOOLEAN NOT NULL DEFAULT FALSE,
  state_version             BIGINT NOT NULL DEFAULT 0,
  content_expires_at        TIMESTAMPTZ,
  created_at                TIMESTAMPTZ NOT NULL,
  updated_at                TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_runs_scope ON runs (data_region, tenant_id, team, state, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_runs_repo ON runs (data_region, repo_path, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_runs_mission ON runs (mission_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS run_events (
  workflow_id               TEXT NOT NULL REFERENCES runs(workflow_id) ON DELETE CASCADE,
  seq                       BIGINT NOT NULL,
  event_type                TEXT NOT NULL,
  payload_json              JSONB NOT NULL,
  created_at                TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (workflow_id, seq)
);

CREATE TABLE IF NOT EXISTS review_threads (
  id                        TEXT PRIMARY KEY,
  mission_id                TEXT NOT NULL REFERENCES missions(mission_id) ON DELETE CASCADE,
  workflow_id               TEXT NOT NULL DEFAULT '',
  anchor_kind               TEXT NOT NULL CHECK (anchor_kind IN ('spec','diff','screenshot','criterion')),
  anchor_ref                TEXT NOT NULL,
  author_actor              TEXT NOT NULL,
  body                      TEXT NOT NULL,
  status                    TEXT NOT NULL CHECK (status IN ('open','resolved','steered')),
  created_at                TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS connector_oauth_tokens (
  principal_id              TEXT NOT NULL,
  connector                 TEXT NOT NULL,
  data_region               TEXT NOT NULL,
  encrypted_token_blob      BYTEA NOT NULL,
  scopes                    TEXT NOT NULL,
  updated_at                TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (principal_id, connector, data_region)
);

CREATE TABLE IF NOT EXISTS authz_audit_events (
  id                        TEXT PRIMARY KEY,
  data_region               TEXT NOT NULL,
  principal_id              TEXT NOT NULL,
  principal_kind            TEXT NOT NULL,
  caller_channel            TEXT NOT NULL,
  delegated_by_agent        TEXT NOT NULL DEFAULT '',
  action                    TEXT NOT NULL,
  resource_ref              TEXT NOT NULL,
  allowed                   BOOLEAN NOT NULL,
  rule_matched              TEXT NOT NULL,
  reason                    TEXT NOT NULL,
  created_at                TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_authz_audit_created ON authz_audit_events (data_region, created_at DESC);
