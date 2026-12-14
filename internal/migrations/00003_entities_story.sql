-- +goose Up
CREATE TABLE IF NOT EXISTS entities (
  id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id         uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  kind               text NOT NULL,
  name               text NOT NULL,
  aliases            text[] NOT NULL DEFAULT '{}',
  summary            text NOT NULL DEFAULT '',
  attributes         jsonb NOT NULL DEFAULT '{}',
  source             text NOT NULL CHECK (source IN ('user','ai')),
  status             text NOT NULL DEFAULT 'active'
                     CHECK (status IN ('pending','active','merged','archived')),
  verified           boolean NOT NULL DEFAULT false,
  confidence         real,
  merged_into_id     uuid REFERENCES entities(id) ON DELETE SET NULL,
  origin_document_id uuid REFERENCES documents(id) ON DELETE SET NULL,
  created_at         timestamptz NOT NULL DEFAULT now(),
  updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS entities_name_uq   ON entities (project_id, kind, lower(name)) WHERE status <> 'merged';
CREATE INDEX IF NOT EXISTS entities_kind_idx         ON entities (project_id, kind, status);
CREATE INDEX IF NOT EXISTS entities_aliases_idx      ON entities USING gin (aliases);

CREATE TABLE IF NOT EXISTS document_blocks (
  document_id        uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  block_id           text NOT NULL,
  ord                integer NOT NULL,
  type               text NOT NULL,
  text               text NOT NULL DEFAULT '',
  speaker_entity_id  uuid REFERENCES entities(id) ON DELETE SET NULL,
  speaker_name       text NOT NULL DEFAULT '',
  target_document_id uuid REFERENCES documents(id) ON DELETE SET NULL,
  condition          text,
  PRIMARY KEY (document_id, block_id)
);
CREATE INDEX IF NOT EXISTS document_blocks_ord_idx     ON document_blocks (document_id, ord);
CREATE INDEX IF NOT EXISTS document_blocks_speaker_idx ON document_blocks (speaker_entity_id);
CREATE INDEX IF NOT EXISTS document_blocks_target_idx  ON document_blocks (target_document_id);

CREATE TABLE IF NOT EXISTS entity_mentions (
  id          bigserial PRIMARY KEY,
  project_id  uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  entity_id   uuid NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
  document_id uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  rev         integer NOT NULL,
  block_id    text NOT NULL DEFAULT '',
  quote       text NOT NULL,
  origin      text NOT NULL CHECK (origin IN ('dict','ai')),
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS entity_mentions_entity_idx ON entity_mentions (entity_id, document_id);
CREATE INDEX IF NOT EXISTS entity_mentions_doc_idx    ON entity_mentions (document_id, origin);

CREATE TABLE IF NOT EXISTS entity_facts (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id       uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  entity_id        uuid NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
  document_id      uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  rev              integer NOT NULL,
  block_id         text NOT NULL DEFAULT '',
  block_ord        integer NOT NULL DEFAULT 0,
  fact_type        text NOT NULL CHECK (fact_type IN ('state','event','relation','knowledge','trait')),
  content          text NOT NULL,
  quote            text NOT NULL DEFAULT '',
  target_entity_id uuid REFERENCES entities(id) ON DELETE SET NULL,
  confidence       real,
  verified         boolean NOT NULL DEFAULT false,
  created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS entity_facts_entity_idx ON entity_facts (entity_id, document_id);
CREATE INDEX IF NOT EXISTS entity_facts_doc_idx    ON entity_facts (document_id);

CREATE TABLE IF NOT EXISTS entity_relations (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id       uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  from_entity_id   uuid NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
  to_entity_id     uuid NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
  kind             text NOT NULL,
  description      text NOT NULL DEFAULT '',
  source           text NOT NULL CHECK (source IN ('user','ai')),
  verified         boolean NOT NULL DEFAULT false,
  document_id      uuid REFERENCES documents(id) ON DELETE SET NULL,
  block_id         text NOT NULL DEFAULT '',
  quote            text NOT NULL DEFAULT '',
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now(),
  CHECK (from_entity_id <> to_entity_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS entity_relations_uq ON entity_relations (from_entity_id, to_entity_id, kind);

CREATE TABLE IF NOT EXISTS foreshadowing (
  id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id         uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  title              text NOT NULL,
  description        text NOT NULL DEFAULT '',
  status             text NOT NULL DEFAULT 'open'
                     CHECK (status IN ('candidate','open','resolved','dropped')),
  source             text NOT NULL CHECK (source IN ('user','ai')),
  verified           boolean NOT NULL DEFAULT false,
  setup_document_id  uuid REFERENCES documents(id) ON DELETE SET NULL,
  setup_block_id     text NOT NULL DEFAULT '',
  setup_quote        text NOT NULL DEFAULT '',
  expected_payoff    text NOT NULL DEFAULT '',
  payoff_document_id uuid REFERENCES documents(id) ON DELETE SET NULL,
  payoff_block_id    text NOT NULL DEFAULT '',
  payoff_quote       text NOT NULL DEFAULT '',
  payoff_detected    boolean NOT NULL DEFAULT false,
  resolved_at        timestamptz,
  created_at         timestamptz NOT NULL DEFAULT now(),
  updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS foreshadowing_status_idx ON foreshadowing (project_id, status);

-- +goose Down
SELECT 1;
