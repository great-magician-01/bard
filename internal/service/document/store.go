package document

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/great-magician-01/bard/internal/editor"
	"github.com/great-magician-01/bard/internal/entity"
)

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

const docColumns = `id, project_id, parent_id, kind, title, sort_key, path, content, content_text, content_hash,
	word_count, meta, current_rev, analyzed_rev, analysis_state, deleted_at, created_at, updated_at`

func prefixedDocColumns(alias string) string {
	cols := strings.Split(docColumns, ",")
	for i, c := range cols {
		cols[i] = alias + "." + strings.TrimSpace(c)
	}
	return strings.Join(cols, ", ")
}

type rowScanner interface{ Scan(dest ...any) error }

func scanDocumentWith(row rowScanner, d *entity.Document, extra ...any) error {
	var content, meta []byte
	dest := []any{&d.ID, &d.ProjectID, &d.ParentID, &d.Kind, &d.Title, &d.SortKey, &d.Path, &content, &d.ContentText,
		&d.ContentHash, &d.WordCount, &meta, &d.CurrentRev, &d.AnalyzedRev, &d.AnalysisState,
		&d.DeletedAt, &d.CreatedAt, &d.UpdatedAt}
	dest = append(dest, extra...)
	if err := row.Scan(dest...); err != nil {
		return err
	}
	d.Content = json.RawMessage(content)
	d.Meta = json.RawMessage(meta)
	if len(d.Content) == 0 {
		d.Content = json.RawMessage(`{"type":"doc","content":[]}`)
	}
	if len(d.Meta) == 0 {
		d.Meta = json.RawMessage(`{}`)
	}
	return nil
}

func scanDocument(row rowScanner) (*entity.Document, error) {
	d := &entity.Document{}
	if err := scanDocumentWith(row, d); err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Service) projectForOwner(ctx context.Context, q querier, ownerID, projectID uuid.UUID) (string, entity.ProjectSettings, error) {
	var kind string
	var rawSettings []byte
	err := q.QueryRow(ctx, `SELECT kind, settings FROM projects WHERE id = $1 AND owner_id = $2 AND deleted_at IS NULL`, projectID, ownerID).Scan(&kind, &rawSettings)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", entity.ProjectSettings{}, entity.ErrNotFound
	}
	if err != nil {
		return "", entity.ProjectSettings{}, err
	}
	return kind, entity.ParseSettings(rawSettings), nil
}

func lockOwnedDocument(ctx context.Context, tx pgx.Tx, ownerID, docID uuid.UUID) (*entity.Document, string, entity.ProjectSettings, error) {
	var content, meta, rawSettings []byte
	d := &entity.Document{}
	var projectKind string
	err := tx.QueryRow(ctx, `SELECT `+prefixedDocColumns("d")+`, p.kind, p.settings
		FROM documents d JOIN projects p ON p.id = d.project_id
		WHERE d.id = $1 AND d.deleted_at IS NULL AND p.deleted_at IS NULL AND p.owner_id = $2
		FOR UPDATE OF d`, docID, ownerID).
		Scan(&d.ID, &d.ProjectID, &d.ParentID, &d.Kind, &d.Title, &d.SortKey, &d.Path, &content, &d.ContentText,
			&d.ContentHash, &d.WordCount, &meta, &d.CurrentRev, &d.AnalyzedRev, &d.AnalysisState,
			&d.DeletedAt, &d.CreatedAt, &d.UpdatedAt, &projectKind, &rawSettings)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", entity.ProjectSettings{}, entity.ErrNotFound
	}
	if err != nil {
		return nil, "", entity.ProjectSettings{}, err
	}
	d.Content = json.RawMessage(content)
	d.Meta = json.RawMessage(meta)
	return d, projectKind, entity.ParseSettings(rawSettings), nil
}

func pruneAutoRevisions(ctx context.Context, tx pgx.Tx, docID uuid.UUID, keep int) error {
	_, err := tx.Exec(ctx, `DELETE FROM document_revisions
		WHERE document_id = $1 AND label IS NULL AND rev NOT IN (
			SELECT rev FROM document_revisions WHERE document_id = $1 AND label IS NULL ORDER BY rev DESC LIMIT $2
		)`, docID, keep)
	return err
}

type dictEntity struct {
	id      uuid.UUID
	kind    string
	name    string
	aliases []string
}

// rebuildDerived regenerates document_blocks and dictionary entity_mentions for
// one document inside the caller's transaction.
func rebuildDerived(ctx context.Context, tx pgx.Tx, projectID, docID uuid.UUID, parsed *editor.Parsed, rev int) error {
	rows, err := tx.Query(ctx, `SELECT id, kind, name, aliases FROM entities
		WHERE project_id = $1 AND status IN ('pending','active')`, projectID)
	if err != nil {
		return err
	}
	var ents []dictEntity
	for rows.Next() {
		var e dictEntity
		if err := rows.Scan(&e.id, &e.kind, &e.name, &e.aliases); err != nil {
			rows.Close()
			return err
		}
		ents = append(ents, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	// Speaker lookup prefers character entities.
	type speakerRef struct {
		id   uuid.UUID
		kind string
	}
	speakers := map[string]speakerRef{}
	for _, e := range ents {
		names := append([]string{e.name}, e.aliases...)
		for _, n := range names {
			key := strings.ToLower(strings.TrimSpace(n))
			if key == "" {
				continue
			}
			existing, ok := speakers[key]
			if !ok || (e.kind == "character" && existing.kind != "character") {
				speakers[key] = speakerRef{id: e.id, kind: e.kind}
			}
		}
	}

	validDocs := map[uuid.UUID]bool{}
	docRows, err := tx.Query(ctx, `SELECT id FROM documents WHERE project_id = $1 AND deleted_at IS NULL`, projectID)
	if err != nil {
		return err
	}
	for docRows.Next() {
		var id uuid.UUID
		if err := docRows.Scan(&id); err != nil {
			docRows.Close()
			return err
		}
		validDocs[id] = true
	}
	docRows.Close()
	if err := docRows.Err(); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `DELETE FROM document_blocks WHERE document_id = $1`, docID); err != nil {
		return err
	}
	for _, b := range parsed.Blocks {
		var speaker *uuid.UUID
		if b.SpeakerName != "" {
			if ref, ok := speakers[strings.ToLower(strings.TrimSpace(b.SpeakerName))]; ok {
				id := ref.id
				speaker = &id
			}
		}
		var target *uuid.UUID
		if b.TargetDocumentID != "" {
			if id, err := uuid.Parse(b.TargetDocumentID); err == nil && validDocs[id] && id != docID {
				target = &id
			}
		}
		var cond *string
		if b.HasCondition {
			c := b.Condition
			cond = &c
		}
		if _, err := tx.Exec(ctx, `INSERT INTO document_blocks
			(document_id, block_id, ord, type, text, speaker_entity_id, speaker_name, target_document_id, condition)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			docID, b.BlockID, b.Ord, b.Type, b.Text, speaker, b.SpeakerName, target, cond); err != nil {
			if isUniqueViolation(err) {
				// ParseContent de-duplicates block ids; this only fires if a caller
				// bypassed it, and a 400 is still better than a bare 500.
				return entity.BadRequest("invalid_content", "文档中存在重复的块 ID")
			}
			return err
		}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM entity_mentions WHERE document_id = $1 AND origin = 'dict'`, docID); err != nil {
		return err
	}
	var entries []editor.MatchEntry
	for _, e := range ents {
		entries = append(entries, editor.MatchEntry{EntityID: e.id, Text: e.name})
		for _, a := range e.aliases {
			entries = append(entries, editor.MatchEntry{EntityID: e.id, Text: a})
		}
	}
	matcher := editor.BuildMatcher(entries)
	seen := map[string]bool{}
	for _, b := range parsed.Blocks {
		if b.Text == "" {
			continue
		}
		for _, m := range matcher.FindAll(b.Text) {
			key := m.EntityID.String() + "|" + b.BlockID + "|" + m.Text
			if seen[key] {
				continue
			}
			seen[key] = true
			if _, err := tx.Exec(ctx, `INSERT INTO entity_mentions
				(project_id, entity_id, document_id, rev, block_id, quote, origin)
				VALUES ($1, $2, $3, $4, $5, $6, 'dict')`,
				projectID, m.EntityID, docID, rev, b.BlockID, m.Text); err != nil {
				return err
			}
		}
	}
	return nil
}

var _ = time.Now
var _ *pgxpool.Pool
