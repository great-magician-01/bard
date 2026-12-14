-- +goose Up
CREATE TABLE IF NOT EXISTS model_profiles (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name         text NOT NULL UNIQUE,
  base_url     text NOT NULL,
  api_key_enc  bytea,
  model        text NOT NULL,
  capabilities jsonb NOT NULL DEFAULT '{}',
  enabled      boolean NOT NULL DEFAULT true,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS ai_bindings (
  purpose    text PRIMARY KEY,
  profile_id uuid NOT NULL REFERENCES model_profiles(id) ON DELETE CASCADE,
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS ai_jobs (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id       uuid REFERENCES projects(id) ON DELETE CASCADE,
  document_id      uuid REFERENCES documents(id) ON DELETE CASCADE,
  kind             text NOT NULL,
  dedupe_key       text NOT NULL DEFAULT '',
  payload          jsonb NOT NULL DEFAULT '{}',
  status           text NOT NULL DEFAULT 'queued'
                   CHECK (status IN ('queued','running','succeeded','failed','canceled')),
  attempts         integer NOT NULL DEFAULT 0,
  max_attempts     integer NOT NULL DEFAULT 3,
  run_after        timestamptz NOT NULL DEFAULT now(),
  locked_by        text,
  started_at       timestamptz,
  finished_at      timestamptz,
  result           jsonb,
  error            text,
  tokens_in        integer NOT NULL DEFAULT 0,
  tokens_out       integer NOT NULL DEFAULT 0,
  model_profile_id uuid REFERENCES model_profiles(id) ON DELETE SET NULL,
  prompt_version   text NOT NULL DEFAULT '',
  requested_by     uuid REFERENCES users(id) ON DELETE SET NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS ai_jobs_dedupe_idx ON ai_jobs (dedupe_key) WHERE status = 'queued' AND dedupe_key <> '';
CREATE INDEX IF NOT EXISTS ai_jobs_poll_idx          ON ai_jobs (status, run_after);
CREATE INDEX IF NOT EXISTS ai_jobs_project_idx       ON ai_jobs (project_id, created_at DESC);

CREATE TABLE IF NOT EXISTS ai_findings (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id  uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  document_id uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  base_rev    integer NOT NULL,
  source      text NOT NULL CHECK (source IN ('rule','ai')),
  category    text NOT NULL,
  severity    text NOT NULL CHECK (severity IN ('info','warn','error')),
  block_id    text NOT NULL DEFAULT '',
  quote       text NOT NULL DEFAULT '',
  title       text NOT NULL,
  message     text NOT NULL,
  evidence    jsonb NOT NULL DEFAULT '[]',
  suggestion  text NOT NULL DEFAULT '',
  fingerprint text NOT NULL,
  status      text NOT NULL DEFAULT 'open'
              CHECK (status IN ('open','accepted','dismissed','resolved','stale')),
  status_note text NOT NULL DEFAULT '',
  handled_by  uuid REFERENCES users(id) ON DELETE SET NULL,
  handled_at  timestamptz,
  job_id      uuid REFERENCES ai_jobs(id) ON DELETE SET NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (document_id, fingerprint)
);
CREATE INDEX IF NOT EXISTS ai_findings_doc_idx     ON ai_findings (document_id, status);
CREATE INDEX IF NOT EXISTS ai_findings_project_idx ON ai_findings (project_id, status, severity);

CREATE TABLE IF NOT EXISTS document_summaries (
  document_id      uuid PRIMARY KEY REFERENCES documents(id) ON DELETE CASCADE,
  project_id       uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  rev              integer NOT NULL,
  summary          text NOT NULL DEFAULT '',
  model_profile_id uuid REFERENCES model_profiles(id) ON DELETE SET NULL,
  prompt_version   text NOT NULL DEFAULT '',
  updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS project_rollups (
  project_id       uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  scope            text NOT NULL,
  summary          text NOT NULL DEFAULT '',
  source_rev       text NOT NULL DEFAULT '',
  model_profile_id uuid REFERENCES model_profiles(id) ON DELETE SET NULL,
  prompt_version   text NOT NULL DEFAULT '',
  updated_at       timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project_id, scope)
);

CREATE TABLE IF NOT EXISTS ai_suggestions (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id       uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  document_id      uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  base_rev         integer NOT NULL,
  kind             text NOT NULL,
  selection        jsonb NOT NULL DEFAULT '{}',
  original         text NOT NULL DEFAULT '',
  generated        text NOT NULL DEFAULT '',
  status           text NOT NULL DEFAULT 'ready'
                   CHECK (status IN ('streaming','ready','accepted','rejected','stale','failed')),
  model_profile_id uuid REFERENCES model_profiles(id) ON DELETE SET NULL,
  prompt_version   text NOT NULL DEFAULT '',
  created_by       uuid REFERENCES users(id) ON DELETE SET NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS ai_suggestions_doc_idx ON ai_suggestions (document_id, created_at DESC);

CREATE TABLE IF NOT EXISTS asset_prompts (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id      uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  entity_id       uuid REFERENCES entities(id) ON DELETE SET NULL,
  asset_type      text NOT NULL CHECK (asset_type IN ('portrait','avatar','scene','prop','cg','icon')),
  title           text NOT NULL DEFAULT '',
  prompt_zh       text NOT NULL DEFAULT '',
  prompt_en       text NOT NULL DEFAULT '',
  negative_prompt text NOT NULL DEFAULT '',
  params          jsonb NOT NULL DEFAULT '{}',
  status          text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','ready','generated','archived')),
  result_path     text NOT NULL DEFAULT '',
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS asset_prompts_project_idx ON asset_prompts (project_id, asset_type, status);

CREATE TABLE IF NOT EXISTS usage_ledger (
  id               bigserial PRIMARY KEY,
  user_id          uuid REFERENCES users(id) ON DELETE SET NULL,
  project_id       uuid REFERENCES projects(id) ON DELETE CASCADE,
  purpose          text NOT NULL,
  model_profile_id uuid REFERENCES model_profiles(id) ON DELETE SET NULL,
  model            text NOT NULL DEFAULT '',
  tokens_in        integer NOT NULL DEFAULT 0,
  tokens_out       integer NOT NULL DEFAULT 0,
  cost_estimate    numeric(12,6) NOT NULL DEFAULT 0,
  job_id           uuid REFERENCES ai_jobs(id) ON DELETE SET NULL,
  estimated        boolean NOT NULL DEFAULT false,
  created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS usage_ledger_project_idx ON usage_ledger (project_id, created_at DESC);
CREATE INDEX IF NOT EXISTS usage_ledger_time_idx    ON usage_ledger (created_at DESC);

CREATE TABLE IF NOT EXISTS annotations (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id   uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  document_id  uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  block_id     text NOT NULL DEFAULT '',
  start_offset integer NOT NULL DEFAULT 0,
  end_offset   integer NOT NULL DEFAULT 0,
  quote        text NOT NULL DEFAULT '',
  body         text NOT NULL DEFAULT '',
  author_id    uuid REFERENCES users(id) ON DELETE SET NULL,
  resolved     boolean NOT NULL DEFAULT false,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS annotations_doc_idx ON annotations (document_id, created_at);

-- +goose Down
SELECT 1;
