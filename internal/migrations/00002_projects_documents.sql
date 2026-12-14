-- +goose Up
CREATE TABLE IF NOT EXISTS projects (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  owner_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name       text NOT NULL,
  kind       text NOT NULL CHECK (kind IN ('novel','game')),
  settings   jsonb NOT NULL DEFAULT '{}',
  deleted_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS projects_owner_idx ON projects (owner_id, updated_at DESC) WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS documents (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id     uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  parent_id      uuid REFERENCES documents(id) ON DELETE CASCADE,
  kind           text NOT NULL,
  title          text NOT NULL,
  sort_key       text NOT NULL,
  path           text NOT NULL,
  content        jsonb NOT NULL DEFAULT '{"type":"doc","content":[]}',
  content_text   text NOT NULL DEFAULT '',
  content_hash   text NOT NULL DEFAULT '',
  word_count     integer NOT NULL DEFAULT 0,
  meta           jsonb NOT NULL DEFAULT '{}',
  current_rev    integer NOT NULL DEFAULT 0,
  analyzed_rev   integer NOT NULL DEFAULT 0,
  analysis_state text NOT NULL DEFAULT 'idle' CHECK (analysis_state IN ('idle','queued','running','failed')),
  deleted_at     timestamptz,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS documents_tree_idx ON documents (project_id, parent_id, sort_key) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS documents_path_idx ON documents (project_id, path)             WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS documents_kind_idx ON documents (project_id, kind)             WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS document_revisions (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  document_id  uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  rev          integer NOT NULL,
  content      jsonb NOT NULL,
  content_text text NOT NULL,
  content_hash text NOT NULL,
  word_count   integer NOT NULL,
  source       text NOT NULL CHECK (source IN ('user','ai','restore')),
  label        text,
  created_by   uuid REFERENCES users(id) ON DELETE SET NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (document_id, rev)
);
CREATE INDEX IF NOT EXISTS document_revisions_list_idx ON document_revisions (document_id, rev DESC);

-- project_daily accumulates the net newly written words per project and day so
-- the project list and status bar can show "today's words" without scanning
-- every revision.
CREATE TABLE IF NOT EXISTS project_daily (
  project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  day        date NOT NULL,
  words      integer NOT NULL DEFAULT 0,
  PRIMARY KEY (project_id, day)
);

-- +goose Down
SELECT 1;
