package document

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/great-magician-01/bard/internal/editor"
	"github.com/great-magician-01/bard/internal/entity"
)

// maxTreeDepth bounds every recursive walk so a corrupted parent chain can
// never turn a request into an unbounded query.
const maxTreeDepth = 128

// lockProject serializes the tree mutations of one project. Create, Move,
// Delete and Untrash take it before they read sibling keys or rewrite paths,
// so two concurrent requests cannot allocate the same sort key, and a delete
// cannot race a move of the same subtree.
func lockProject(ctx context.Context, tx pgx.Tx, projectID uuid.UUID) error {
	// A transaction-scoped advisory lock serializes cooperating tree mutations
	// without blocking ordinary document saves, which also update projects.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('bard-document-tree'), hashtext($1::text))`, projectID); err != nil {
		return err
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, "SELECT id FROM projects WHERE id = $1 AND deleted_at IS NULL", projectID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return entity.ErrNotFound
	}
	return err
}

// refreshSubtreePaths rewrites path for the document and its live descendants
// from parent_id links (never from a path prefix), so a duplicated or stale
// path on an unrelated branch cannot be dragged along.
func refreshSubtreePaths(ctx context.Context, tx pgx.Tx, projectID, rootID uuid.UUID, rootPath string) error {
	return rewriteSubtreePaths(ctx, tx, projectID, rootID, rootPath, true)
}

// rewriteSubtreePaths is the shared implementation. liveOnly=false is used
// while a subtree still sits in the trash, so the paths are already correct
// before the rows become visible again and there is no window where a restored
// path could collide with a live one.
func rewriteSubtreePaths(ctx context.Context, tx pgx.Tx, projectID, rootID uuid.UUID, rootPath string, liveOnly bool) error {
	deletedFilter := ""
	if liveOnly {
		deletedFilter = " AND c.deleted_at IS NULL"
	}
	_, err := tx.Exec(ctx, `WITH RECURSIVE sub AS (
			SELECT d.id, 1 AS depth, $3::text AS new_path, ARRAY[d.id] AS seen
			FROM documents d
			WHERE d.id = $1 AND d.project_id = $2
			UNION ALL
			SELECT c.id, s.depth + 1, s.new_path || '!' || c.sort_key, s.seen || c.id
			FROM documents c
			JOIN sub s ON c.parent_id = s.id
			WHERE c.project_id = $2`+deletedFilter+`
				AND NOT (c.id = ANY(s.seen)) AND s.depth < $4
		)
		UPDATE documents d SET path = sub.new_path
		FROM sub
		WHERE d.id = sub.id AND d.path IS DISTINCT FROM sub.new_path`,
		rootID, projectID, rootPath, maxTreeDepth)
	return err
}

// softDeleteSubtree trashes the document and every descendant found through
// parent_id instead of matching path LIKE, so documents that happen to share a
// path prefix are left untouched.
func softDeleteSubtree(ctx context.Context, tx pgx.Tx, projectID, rootID uuid.UUID) error {
	_, err := tx.Exec(ctx, `WITH RECURSIVE sub AS (
			SELECT d.id, 1 AS depth, ARRAY[d.id] AS seen
			FROM documents d
			WHERE d.id = $2 AND d.project_id = $1 AND d.deleted_at IS NULL
			UNION ALL
			SELECT c.id, s.depth + 1, s.seen || c.id
			FROM documents c
			JOIN sub s ON c.parent_id = s.id
			WHERE c.project_id = $1 AND c.deleted_at IS NULL
				AND NOT (c.id = ANY(s.seen)) AND s.depth < $3
		)
		UPDATE documents d SET deleted_at = now(), updated_at = now()
		FROM sub WHERE d.id = sub.id`, projectID, rootID, maxTreeDepth)
	return err
}

// restoreSubtree clears deleted_at for the document and every descendant found
// through parent_id.
func restoreSubtree(ctx context.Context, tx pgx.Tx, projectID, rootID uuid.UUID) error {
	_, err := tx.Exec(ctx, `WITH RECURSIVE sub AS (
			SELECT d.id, 1 AS depth, ARRAY[d.id] AS seen
			FROM documents d
			WHERE d.id = $2 AND d.project_id = $1
			UNION ALL
			SELECT c.id, s.depth + 1, s.seen || c.id
			FROM documents c
			JOIN sub s ON c.parent_id = s.id
			WHERE c.project_id = $1
				AND NOT (c.id = ANY(s.seen)) AND s.depth < $3
		)
		UPDATE documents d SET deleted_at = NULL, updated_at = now()
		FROM sub WHERE d.id = sub.id AND d.deleted_at IS NOT NULL`, projectID, rootID, maxTreeDepth)
	return err
}

// isDescendant reports whether candidate sits somewhere below ancestor by
// following parent_id, which is immune to duplicated path values.
func isDescendant(ctx context.Context, q querier, projectID, ancestorID, candidateID uuid.UUID) (bool, error) {
	var found bool
	err := q.QueryRow(ctx, `WITH RECURSIVE chain AS (
			SELECT d.id, d.parent_id, 1 AS depth, ARRAY[d.id] AS seen
			FROM documents d
			WHERE d.id = $1 AND d.project_id = $3
			UNION ALL
			SELECT d.id, d.parent_id, c.depth + 1, c.seen || d.id
			FROM documents d
			JOIN chain c ON d.id = c.parent_id
			WHERE d.project_id = $3 AND NOT (d.id = ANY(c.seen)) AND c.depth < $4
		)
		SELECT EXISTS (SELECT 1 FROM chain WHERE id = $2)`, candidateID, ancestorID, projectID, maxTreeDepth).Scan(&found)
	return found, err
}

// subtreeRow is one trashed document considered while repairing sort keys.
type subtreeRow struct {
	id        uuid.UUID
	parentID  *uuid.UUID
	sortKey   string
	createdAt time.Time
}

// dedupeSubtreeSortKeys deterministically re-keys a trashed subtree before it is
// restored. Two things can break the live sibling-key invariant: the restored
// root may take a key that a sibling created while it was trashed already owns,
// and the subtree itself may hold duplicate keys (a child deleted before its
// parent can share a key with a newer sibling). Rows are visited per parent in
// (created_at, id) order: the first owner keeps its key and every later
// collision is appended after the parent's highest key, which includes the keys
// of live siblings outside the subtree. It returns the root's final sort key.
func dedupeSubtreeSortKeys(ctx context.Context, tx pgx.Tx, projectID, rootID uuid.UUID) (string, error) {
	rows, err := tx.Query(ctx, `WITH RECURSIVE sub AS (
			SELECT d.id, d.parent_id, d.sort_key, d.created_at, 1 AS depth, ARRAY[d.id] AS seen
			FROM documents d
			WHERE d.id = $1 AND d.project_id = $2
			UNION ALL
			SELECT c.id, c.parent_id, c.sort_key, c.created_at, s.depth + 1, s.seen || c.id
			FROM documents c
			JOIN sub s ON c.parent_id = s.id
			WHERE c.project_id = $2 AND NOT (c.id = ANY(s.seen)) AND s.depth < $3
		)
		SELECT id, parent_id, sort_key, created_at FROM sub`, rootID, projectID, maxTreeDepth)
	if err != nil {
		return "", err
	}
	var subtree []subtreeRow
	for rows.Next() {
		var row subtreeRow
		if err := rows.Scan(&row.id, &row.parentID, &row.sortKey, &row.createdAt); err != nil {
			rows.Close()
			return "", err
		}
		subtree = append(subtree, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", err
	}

	inside := make(map[uuid.UUID]bool, len(subtree))
	for _, row := range subtree {
		inside[row.id] = true
	}
	groups := make(map[uuid.UUID][]subtreeRow, len(subtree))
	var groupOrder []uuid.UUID
	for _, row := range subtree {
		key := uuid.Nil
		if row.parentID != nil {
			key = *row.parentID
		}
		if _, ok := groups[key]; !ok {
			groupOrder = append(groupOrder, key)
		}
		groups[key] = append(groups[key], row)
	}

	rootKey := ""
	for _, key := range groupOrder {
		members := groups[key]
		sort.Slice(members, func(i, j int) bool {
			if !members[i].createdAt.Equal(members[j].createdAt) {
				return members[i].createdAt.Before(members[j].createdAt)
			}
			return members[i].id.String() < members[j].id.String()
		})
		var parentID *uuid.UUID
		if key != uuid.Nil {
			id := key
			parentID = &id
		}
		taken := map[string]bool{}
		maxKey := ""
		if !inside[key] {
			// The parent lives outside the trash, so its live children keep their
			// keys and the restored rows must not steal them.
			liveRows, err := tx.Query(ctx, `SELECT sort_key FROM documents
				WHERE project_id = $1 AND parent_id IS NOT DISTINCT FROM $2 AND deleted_at IS NULL`, projectID, parentID)
			if err != nil {
				return "", err
			}
			for liveRows.Next() {
				var liveKey string
				if err := liveRows.Scan(&liveKey); err != nil {
					liveRows.Close()
					return "", err
				}
				taken[liveKey] = true
				if liveKey > maxKey {
					maxKey = liveKey
				}
			}
			liveRows.Close()
			if err := liveRows.Err(); err != nil {
				return "", err
			}
		}
		for _, row := range members {
			if row.sortKey > maxKey {
				maxKey = row.sortKey
			}
		}
		cursor := maxKey
		for _, row := range members {
			restoredKey := row.sortKey
			if restoredKey == "" || taken[restoredKey] {
				next, err := editor.Between(cursor, "")
				if err != nil {
					return "", err
				}
				restoredKey = next
				cursor = next
				if _, err := tx.Exec(ctx, `UPDATE documents SET sort_key = $2, updated_at = now() WHERE id = $1`, row.id, restoredKey); err != nil {
					return "", err
				}
			}
			taken[restoredKey] = true
			if row.id == rootID {
				rootKey = restoredKey
			}
		}
	}
	return rootKey, nil
}

// ownedProjectOf resolves the live project of an owned live document.
func (s *Service) ownedProjectOf(ctx context.Context, ownerID, docID uuid.UUID) (uuid.UUID, error) {
	var projectID uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT d.project_id FROM documents d JOIN projects p ON p.id = d.project_id
		WHERE d.id = $1 AND d.deleted_at IS NULL AND p.deleted_at IS NULL AND p.owner_id = $2`, docID, ownerID).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, entity.ErrNotFound
	}
	return projectID, err
}

// isUniqueViolation reports a PostgreSQL unique constraint violation.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
