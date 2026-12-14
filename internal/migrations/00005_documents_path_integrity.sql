-- +goose Up
-- Concurrent creates could allocate the same sort key under one parent, which
-- produced duplicate document paths and let a delete or move drag an unrelated
-- subtree along. Repair the stored tree first, then enforce both invariants.

-- 1. Give duplicate live sibling sort keys a distinct base62 suffix.
WITH ranked AS (
  SELECT id,
         row_number() OVER (
           PARTITION BY project_id,
                        COALESCE(parent_id, '00000000-0000-0000-0000-000000000000'::uuid),
                        sort_key
           ORDER BY created_at, id
         ) AS rn
  FROM documents
  WHERE deleted_at IS NULL
)
UPDATE documents d
SET sort_key = d.sort_key || lpad(r.rn::text, 3, '0') || substr(replace(d.id::text, '-', ''), 1, 8)
FROM ranked r
WHERE d.id = r.id AND r.rn > 1;

-- 2. Recompute every live path from the parent_id chain instead of trusting the
-- stored path prefix.
WITH RECURSIVE tree AS (
  SELECT id, sort_key, ''::text AS parent_path, 1 AS depth, ARRAY[id] AS seen
  FROM documents
  WHERE deleted_at IS NULL AND parent_id IS NULL
  UNION ALL
  SELECT c.id, c.sort_key, t.parent_path || '!' || t.sort_key, t.depth + 1, t.seen || c.id
  FROM documents c
  JOIN tree t ON c.parent_id = t.id
  WHERE c.deleted_at IS NULL AND NOT (c.id = ANY(t.seen)) AND t.depth < 128
)
UPDATE documents d
SET path = t.parent_path || '!' || t.sort_key
FROM tree t
WHERE d.id = t.id AND d.path IS DISTINCT FROM t.parent_path || '!' || t.sort_key;

-- 3. Last resort for live rows that no longer hang off a live root (orphans or
-- corrupt parent chains): make their path unique without touching the tree.
WITH dup AS (
  SELECT id,
         row_number() OVER (PARTITION BY project_id, path ORDER BY created_at, id) AS rn
  FROM documents
  WHERE deleted_at IS NULL
)
UPDATE documents d
SET path = d.path || '!' || replace(d.id::text, '-', '')
FROM dup
WHERE d.id = dup.id AND dup.rn > 1;

-- 4. Enforce what the service now guarantees.
CREATE UNIQUE INDEX IF NOT EXISTS documents_path_uq
  ON documents (project_id, path) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS documents_sibling_key_uq
  ON documents (project_id, COALESCE(parent_id, '00000000-0000-0000-0000-000000000000'::uuid), sort_key)
  WHERE deleted_at IS NULL;

-- +goose Down
DROP INDEX IF EXISTS documents_sibling_key_uq;
DROP INDEX IF EXISTS documents_path_uq;
