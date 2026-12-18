-- Mission Templates Schema (SQLite)

CREATE TABLE IF NOT EXISTS mission_templates (
  id                TEXT PRIMARY KEY,
  name              TEXT NOT NULL,
  description       TEXT NOT NULL DEFAULT '',
  lane              TEXT NOT NULL,
  default_tier      TEXT NOT NULL,
  prompt_template   TEXT NOT NULL,
  target_repos      TEXT NOT NULL,
  created_by        TEXT NOT NULL DEFAULT '',
  updated_at        TEXT NOT NULL
);
