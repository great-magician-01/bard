// Package entity owns the entity library, mention/dialogue tables,
// foreshadowing and project search.
package entity

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/events"
	"github.com/great-magician-01/bard/internal/logger"
)

// Service implements entity and foreshadowing use cases.
type Service struct {
	pool *pgxpool.Pool
	bus  *events.Bus
	log  *logger.Logger

	// hookMu guards entitiesHook, which the composition root installs so entity
	// changes can refresh derived project data without importing that package.
	hookMu       sync.RWMutex
	entitiesHook func(projectID uuid.UUID)
}

// New builds the entity service.
func New(pool *pgxpool.Pool, bus *events.Bus, log *logger.Logger) *Service {
	return &Service{pool: pool, bus: bus, log: log}
}

// SetEntitiesChangedHook installs a callback invoked after every
// entities.changed event, including the ones published by the AI pipeline.
func (s *Service) SetEntitiesChangedHook(fn func(projectID uuid.UUID)) {
	s.hookMu.Lock()
	s.entitiesHook = fn
	s.hookMu.Unlock()
}

func (s *Service) publish(projectID uuid.UUID, ev events.Event) {
	if s.bus != nil {
		ev.ProjectID = projectID.String()
		s.bus.Publish(projectID.String(), ev)
	}
	if ev.Type != "entities.changed" {
		return
	}
	s.hookMu.RLock()
	hook := s.entitiesHook
	s.hookMu.RUnlock()
	if hook != nil {
		hook(projectID)
	}
}

func (s *Service) projectKind(ctx context.Context, ownerID, projectID uuid.UUID) (string, error) {
	var kind string
	err := s.pool.QueryRow(ctx, `SELECT kind FROM projects WHERE id = $1 AND owner_id = $2 AND deleted_at IS NULL`, projectID, ownerID).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", entity.ErrNotFound
	}
	return kind, err
}

type rowScanner interface{ Scan(dest ...any) error }

const entityColumns = `e.id, e.project_id, e.kind, e.name, e.aliases, e.summary, e.attributes, e.source, e.status,
	e.verified, e.confidence, e.merged_into_id, e.origin_document_id, e.created_at, e.updated_at`

const entityColumnsPlain = `id, project_id, kind, name, aliases, summary, attributes, source, status,
	verified, confidence, merged_into_id, origin_document_id, created_at, updated_at`

const mentionDocsExpr = `(SELECT COUNT(DISTINCT em.document_id) FROM entity_mentions em
	JOIN documents md ON md.id = em.document_id
	WHERE em.entity_id = e.id AND md.deleted_at IS NULL AND md.kind IN ('chapter','scene'))`

func scanEntity(row rowScanner, extra ...any) (*entity.Entity, error) {
	var e entity.Entity
	var attrs []byte
	dest := []any{&e.ID, &e.ProjectID, &e.Kind, &e.Name, &e.Aliases, &e.Summary, &attrs, &e.Source, &e.Status,
		&e.Verified, &e.Confidence, &e.MergedIntoID, &e.OriginDocumentID, &e.CreatedAt, &e.UpdatedAt}
	dest = append(dest, extra...)
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}
	e.Attributes = map[string]any{}
	if len(attrs) > 0 {
		_ = json.Unmarshal(attrs, &e.Attributes)
	}
	if e.Aliases == nil {
		e.Aliases = []string{}
	}
	return &e, nil
}

func isUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func normalizeAliases(name string, aliases []string) ([]string, error) {
	out := make([]string, 0, len(aliases))
	seen := map[string]bool{strings.ToLower(strings.TrimSpace(name)): true}
	for _, a := range aliases {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if len([]rune(a)) > 80 {
			return nil, entity.BadRequest("invalid_request", "别名不超过 80 字")
		}
		key := strings.ToLower(a)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, a)
	}
	if len(out) > 20 {
		return nil, entity.BadRequest("invalid_request", "别名最多 20 个")
	}
	return out, nil
}

// List returns entities of an owned project.
func (s *Service) List(ctx context.Context, ownerID, projectID uuid.UUID, kind, status string) ([]entity.Entity, error) {
	projectKind, err := s.projectKind(ctx, ownerID, projectID)
	if err != nil {
		return nil, err
	}
	query := `SELECT ` + entityColumns + `, ` + mentionDocsExpr + `
		FROM entities e WHERE e.project_id = $1`
	args := []any{projectID}
	if kind != "" {
		if !entity.EntityKindAllowed(projectKind, kind) {
			return nil, entity.BadRequest("invalid_request", "当前项目类型不支持该实体类型")
		}
		args = append(args, kind)
		query += ` AND e.kind = $` + itoa(len(args))
	}
	switch status {
	case "":
		query += ` AND e.status IN ('pending','active')`
	case entity.EntityPending, entity.EntityActive, entity.EntityArchived:
		args = append(args, status)
		query += ` AND e.status = $` + itoa(len(args))
	default:
		return nil, entity.BadRequest("invalid_request", "无效的实体状态筛选")
	}
	query += ` ORDER BY e.kind, lower(e.name)`
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []entity.Entity{}
	for rows.Next() {
		var docs int
		e, err := scanEntity(rows, &docs)
		if err != nil {
			return nil, err
		}
		e.MentionDocs = docs
		out = append(out, *e)
	}
	return out, rows.Err()
}

func itoa(n int) string {
	switch {
	case n < 10:
		return string(rune('0' + n))
	default:
		return "10"
	}
}

// EntityInput is used to create an entity.
type EntityInput struct {
	Kind       string
	Name       string
	Aliases    []string
	Summary    string
	Attributes map[string]any
}

// EntityPatch updates selected entity fields.
type EntityPatch struct {
	Name       *string
	Aliases    *[]string
	Summary    *string
	Attributes *map[string]any
}

func validateEntityFields(kind, name, summary string) (string, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 80 {
		return "", "", entity.BadRequest("invalid_request", "实体名称不能为空且不超过 80 字")
	}
	summary = strings.TrimSpace(summary)
	if len([]rune(summary)) > 4000 {
		return "", "", entity.BadRequest("invalid_request", "摘要不超过 4000 字")
	}
	return name, summary, nil
}

// Create adds a user-maintained entity card.
func (s *Service) Create(ctx context.Context, ownerID, projectID uuid.UUID, in EntityInput) (*entity.Entity, error) {
	projectKind, err := s.projectKind(ctx, ownerID, projectID)
	if err != nil {
		return nil, err
	}
	if !entity.EntityKindAllowed(projectKind, in.Kind) {
		return nil, entity.BadRequest("invalid_kind", "当前项目类型不支持该实体类型")
	}
	name, summary, err := validateEntityFields(in.Kind, in.Name, in.Summary)
	if err != nil {
		return nil, err
	}
	aliases, err := normalizeAliases(name, in.Aliases)
	if err != nil {
		return nil, err
	}
	attrs := in.Attributes
	if attrs == nil {
		attrs = map[string]any{}
	}
	attrsJSON, _ := json.Marshal(attrs)
	row := s.pool.QueryRow(ctx, `INSERT INTO entities
		(project_id, kind, name, aliases, summary, attributes, source, status, verified)
		VALUES ($1, $2, $3, $4, $5, $6, 'user', 'active', true)
		RETURNING `+entityColumnsPlain, projectID, in.Kind, name, aliases, summary, attrsJSON)
	e, err := scanEntity(row)
	if err != nil {
		if isUnique(err) {
			return nil, entity.Conflict("entity_exists", "同类型下已存在同名实体")
		}
		return nil, err
	}
	s.publish(projectID, events.Event{Type: "entities.changed"})
	return e, nil
}

func (s *Service) ownedEntity(ctx context.Context, ownerID, entityID uuid.UUID) (*entity.Entity, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+entityColumns+`, `+mentionDocsExpr+`
		FROM entities e JOIN projects p ON p.id = e.project_id
		WHERE e.id = $1 AND p.owner_id = $2 AND p.deleted_at IS NULL`, entityID, ownerID)
	var docs int
	e, err := scanEntity(row, &docs)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	e.MentionDocs = docs
	return e, nil
}

// Get returns an entity card with facts, relations and mentions.
func (s *Service) Get(ctx context.Context, ownerID, entityID uuid.UUID) (*entity.EntityDetail, error) {
	e, err := s.ownedEntity(ctx, ownerID, entityID)
	if err != nil {
		return nil, err
	}
	detail := &entity.EntityDetail{Entity: *e, Facts: []entity.EntityFact{}, Relations: []entity.EntityRelation{}, Mentions: []entity.MentionDoc{}}

	rows, err := s.pool.Query(ctx, `SELECT f.id, f.project_id, f.entity_id, f.document_id, d.title, d.path, f.rev, f.block_id, f.block_ord,
			f.fact_type, f.content, f.quote, f.target_entity_id, f.confidence, f.verified, f.created_at
		FROM entity_facts f JOIN documents d ON d.id = f.document_id
		WHERE f.entity_id = $1 ORDER BY d.path COLLATE "C", f.block_ord, f.created_at`, entityID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var f entity.EntityFact
		if err := rows.Scan(&f.ID, &f.ProjectID, &f.EntityID, &f.DocumentID, &f.DocumentTitle, &f.DocumentPath,
			&f.Rev, &f.BlockID, &f.BlockOrd, &f.FactType, &f.Content, &f.Quote, &f.TargetEntityID,
			&f.Confidence, &f.Verified, &f.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		detail.Facts = append(detail.Facts, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	relRows, err := s.pool.Query(ctx, `SELECT r.id, r.project_id, r.from_entity_id, fe.name, r.to_entity_id, te.name,
			r.kind, r.description, r.source, r.verified, r.document_id, r.block_id, r.quote, r.created_at, r.updated_at
		FROM entity_relations r
		JOIN entities fe ON fe.id = r.from_entity_id
		JOIN entities te ON te.id = r.to_entity_id
		WHERE r.project_id = $1 AND (r.from_entity_id = $2 OR r.to_entity_id = $2)
		ORDER BY r.created_at`, e.ProjectID, entityID)
	if err != nil {
		return nil, err
	}
	for relRows.Next() {
		var r entity.EntityRelation
		if err := relRows.Scan(&r.ID, &r.ProjectID, &r.FromEntityID, &r.FromName, &r.ToEntityID, &r.ToName,
			&r.Kind, &r.Description, &r.Source, &r.Verified, &r.DocumentID, &r.BlockID, &r.Quote, &r.CreatedAt, &r.UpdatedAt); err != nil {
			relRows.Close()
			return nil, err
		}
		detail.Relations = append(detail.Relations, r)
	}
	relRows.Close()
	if err := relRows.Err(); err != nil {
		return nil, err
	}

	mentionRows, err := s.pool.Query(ctx, `SELECT em.document_id, d.title, COUNT(*)
		FROM entity_mentions em JOIN documents d ON d.id = em.document_id
		WHERE em.entity_id = $1 AND d.deleted_at IS NULL
		GROUP BY em.document_id, d.title, d.path ORDER BY d.path COLLATE "C"`, entityID)
	if err != nil {
		return nil, err
	}
	for mentionRows.Next() {
		var m entity.MentionDoc
		if err := mentionRows.Scan(&m.DocumentID, &m.Title, &m.Count); err != nil {
			mentionRows.Close()
			return nil, err
		}
		detail.Mentions = append(detail.Mentions, m)
	}
	mentionRows.Close()
	return detail, mentionRows.Err()
}

// Update edits an entity card; user edits confirm AI entities.
func (s *Service) Update(ctx context.Context, ownerID, entityID uuid.UUID, patch EntityPatch) (*entity.Entity, error) {
	e, err := s.ownedEntity(ctx, ownerID, entityID)
	if err != nil {
		return nil, err
	}
	name, summary := e.Name, e.Summary
	if patch.Name != nil {
		name = *patch.Name
	}
	if patch.Summary != nil {
		summary = *patch.Summary
	}
	name, summary, err = validateEntityFields(e.Kind, name, summary)
	if err != nil {
		return nil, err
	}
	aliases := e.Aliases
	if patch.Aliases != nil {
		aliases, err = normalizeAliases(name, *patch.Aliases)
		if err != nil {
			return nil, err
		}
	} else if patch.Name != nil {
		aliases, _ = normalizeAliases(name, e.Aliases)
	}
	attrs := e.Attributes
	if patch.Attributes != nil {
		attrs = *patch.Attributes
	}
	attrsJSON, _ := json.Marshal(attrs)
	status := e.Status
	if status == entity.EntityPending {
		status = entity.EntityActive
	}
	row := s.pool.QueryRow(ctx, `UPDATE entities AS e SET name = $2, aliases = $3, summary = $4, attributes = $5,
			status = $6, verified = true, updated_at = now()
		WHERE e.id = $1 RETURNING `+entityColumns+`, `+mentionDocsExpr,
		entityID, name, aliases, summary, attrsJSON, status)
	var docs int
	updated, err := scanEntity(row, &docs)
	if err != nil {
		if isUnique(err) {
			return nil, entity.Conflict("entity_exists", "同类型下已存在同名实体")
		}
		return nil, err
	}
	updated.MentionDocs = docs
	s.publish(e.ProjectID, events.Event{Type: "entities.changed"})
	return updated, nil
}

// Verify confirms an AI-extracted entity.
func (s *Service) Verify(ctx context.Context, ownerID, entityID uuid.UUID) (*entity.Entity, error) {
	if _, err := s.ownedEntity(ctx, ownerID, entityID); err != nil {
		return nil, err
	}
	row := s.pool.QueryRow(ctx, `UPDATE entities AS e SET verified = true,
			status = CASE WHEN e.status = 'pending' THEN 'active' ELSE e.status END, updated_at = now()
		WHERE e.id = $1 RETURNING `+entityColumns+`, `+mentionDocsExpr, entityID)
	var docs int
	updated, err := scanEntity(row, &docs)
	if err != nil {
		return nil, err
	}
	updated.MentionDocs = docs
	return updated, nil
}

// Archive hides an entity from highlights and lists.
func (s *Service) Archive(ctx context.Context, ownerID, entityID uuid.UUID) error {
	e, err := s.ownedEntity(ctx, ownerID, entityID)
	if err != nil {
		return err
	}
	if e.Status == entity.EntityMerged {
		return entity.BadRequest("invalid_state", "已合并的实体不能归档")
	}
	if _, err := s.pool.Exec(ctx, `UPDATE entities SET status = 'archived', updated_at = now() WHERE id = $1`, entityID); err != nil {
		return err
	}
	s.publish(e.ProjectID, events.Event{Type: "entities.changed"})
	return nil
}

// Merge folds sourceID into targetID.
func (s *Service) Merge(ctx context.Context, ownerID, sourceID, targetID uuid.UUID) (*entity.Entity, error) {
	if sourceID == targetID {
		return nil, entity.BadRequest("invalid_request", "不能把实体合并到自己")
	}
	source, err := s.ownedEntity(ctx, ownerID, sourceID)
	if err != nil {
		return nil, err
	}
	target, err := s.ownedEntity(ctx, ownerID, targetID)
	if err != nil {
		return nil, err
	}
	if source.ProjectID != target.ProjectID {
		return nil, entity.BadRequest("invalid_request", "只能合并同一项目内的实体")
	}
	if source.Status == entity.EntityMerged || target.Status == entity.EntityMerged {
		return nil, entity.BadRequest("invalid_state", "已合并的实体不能再次合并")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	stmts := []struct {
		sql  string
		args []any
	}{
		{`UPDATE entity_mentions SET entity_id = $2 WHERE entity_id = $1`, []any{sourceID, targetID}},
		{`UPDATE entity_facts SET entity_id = $2 WHERE entity_id = $1`, []any{sourceID, targetID}},
		// Derived dialogue rows point at the speaker; leaving them on the merged
		// source would orphan every speaker reference in the script.
		{`UPDATE document_blocks SET speaker_entity_id = $2 WHERE speaker_entity_id = $1`, []any{sourceID, targetID}},
		{`UPDATE entity_facts SET target_entity_id = $2 WHERE target_entity_id = $1`, []any{sourceID, targetID}},
		{`DELETE FROM entity_relations WHERE from_entity_id = $1 OR to_entity_id = $1 OR (from_entity_id = $2 AND to_entity_id = $2)`, []any{sourceID, targetID}},
	}
	for _, st := range stmts {
		if _, err := tx.Exec(ctx, st.sql, st.args...); err != nil {
			return nil, err
		}
	}
	aliases, _ := normalizeAliases(target.Name, append(append([]string{}, target.Aliases...), append([]string{source.Name}, source.Aliases...)...))
	verified := target.Verified || source.Verified
	row := tx.QueryRow(ctx, `UPDATE entities AS e SET aliases = $2, verified = $3,
			status = CASE WHEN $3 THEN CASE WHEN e.status = 'pending' THEN 'active' ELSE e.status END ELSE e.status END,
			updated_at = now()
		WHERE e.id = $1 RETURNING `+entityColumns, targetID, aliases, verified)
	if _, err := scanEntity(row); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE entities SET status = 'merged', merged_into_id = $2, updated_at = now() WHERE id = $1`, sourceID, targetID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.publish(target.ProjectID, events.Event{Type: "entities.changed"})
	return s.ownedEntity(ctx, ownerID, targetID)
}

// Mentions builds the appearance table ("出场表").
func (s *Service) Mentions(ctx context.Context, ownerID, projectID uuid.UUID, entityID *uuid.UUID) ([]entity.EntityMentionSummary, error) {
	if _, err := s.projectKind(ctx, ownerID, projectID); err != nil {
		return nil, err
	}
	query := `SELECT e.id, e.name, e.kind FROM entities e
		WHERE e.project_id = $1 AND e.status IN ('pending','active')`
	args := []any{projectID}
	if entityID != nil {
		args = append(args, *entityID)
		query += ` AND e.id = $2`
	}
	query += ` ORDER BY e.kind, lower(e.name)`
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	summaries := []entity.EntityMentionSummary{}
	index := map[uuid.UUID]int{}
	for rows.Next() {
		var sm entity.EntityMentionSummary
		if err := rows.Scan(&sm.EntityID, &sm.Name, &sm.Kind); err != nil {
			rows.Close()
			return nil, err
		}
		sm.Docs = []entity.MentionDoc{}
		index[sm.EntityID] = len(summaries)
		summaries = append(summaries, sm)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	mRows, err := s.pool.Query(ctx, `SELECT em.entity_id, em.document_id, d.title, COUNT(*)
		FROM entity_mentions em JOIN documents d ON d.id = em.document_id
		WHERE em.project_id = $1 AND d.deleted_at IS NULL AND d.kind IN ('chapter','scene')
		GROUP BY em.entity_id, em.document_id, d.title, d.path ORDER BY d.path COLLATE "C"`, projectID)
	if err != nil {
		return nil, err
	}
	defer mRows.Close()
	for mRows.Next() {
		var eid uuid.UUID
		var doc entity.MentionDoc
		if err := mRows.Scan(&eid, &doc.DocumentID, &doc.Title, &doc.Count); err != nil {
			return nil, err
		}
		if idx, ok := index[eid]; ok {
			summaries[idx].Docs = append(summaries[idx].Docs, doc)
			summaries[idx].Total += doc.Count
		}
	}
	return summaries, mRows.Err()
}

// Dialogue groups dialogue blocks by speaker ("台词表").
func (s *Service) Dialogue(ctx context.Context, ownerID, projectID uuid.UUID, entityID *uuid.UUID) ([]entity.DialogueSummary, error) {
	if _, err := s.projectKind(ctx, ownerID, projectID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT b.document_id, d.title, b.block_id, b.ord, b.text, b.speaker_name, b.speaker_entity_id, COALESCE(e.name, '')
		FROM document_blocks b JOIN documents d ON d.id = b.document_id
		LEFT JOIN entities e ON e.id = b.speaker_entity_id
		WHERE d.project_id = $1 AND d.deleted_at IS NULL AND d.kind IN ('chapter','scene') AND b.type = 'dialogue'
		ORDER BY d.path COLLATE "C", b.ord`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type group struct {
		summary entity.DialogueSummary
	}
	groups := map[string]*group{}
	var keys []string
	for rows.Next() {
		var line entity.DialogueLine
		var speakerName string
		var speakerID *uuid.UUID
		var speakerEntityName string
		if err := rows.Scan(&line.DocumentID, &line.DocumentTitle, &line.BlockID, &line.Ord, &line.Text,
			&speakerName, &speakerID, &speakerEntityName); err != nil {
			return nil, err
		}
		if entityID != nil {
			if speakerID == nil || *speakerID != *entityID {
				continue
			}
		}
		key := "name:" + strings.ToLower(strings.TrimSpace(speakerName))
		display := strings.TrimSpace(speakerName)
		if speakerID != nil {
			key = speakerID.String()
			if speakerEntityName != "" {
				display = speakerEntityName
			}
		}
		if display == "" && strings.TrimSpace(line.Text) == "" {
			continue
		}
		if display == "" {
			display = "未登记"
		}
		line.Speaker = display
		g, ok := groups[key]
		if !ok {
			g = &group{summary: entity.DialogueSummary{EntityID: speakerID, Speaker: display, Items: []entity.DialogueLine{}}}
			groups[key] = g
			keys = append(keys, key)
		}
		g.summary.Items = append(g.summary.Items, line)
		g.summary.Lines++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(keys, func(i, j int) bool {
		return groups[keys[i]].summary.Lines > groups[keys[j]].summary.Lines
	})
	out := make([]entity.DialogueSummary, 0, len(keys))
	for _, k := range keys {
		out = append(out, groups[k].summary)
	}
	return out, nil
}

// ---- foreshadowing ----

const foreshadowColumns = `f.id, f.project_id, f.title, f.description, f.status, f.source, f.verified,
	f.setup_document_id, COALESCE(sd.title, ''), f.setup_block_id, f.setup_quote, f.expected_payoff,
	f.payoff_document_id, COALESCE(pd.title, ''), f.payoff_block_id, f.payoff_quote, f.payoff_detected,
	f.resolved_at, f.created_at, f.updated_at`

const foreshadowFrom = `FROM foreshadowing f
	LEFT JOIN documents sd ON sd.id = f.setup_document_id
	LEFT JOIN documents pd ON pd.id = f.payoff_document_id`

func scanForeshadow(row rowScanner) (*entity.Foreshadowing, error) {
	var f entity.Foreshadowing
	err := row.Scan(&f.ID, &f.ProjectID, &f.Title, &f.Description, &f.Status, &f.Source, &f.Verified,
		&f.SetupDocumentID, &f.SetupTitle, &f.SetupBlockID, &f.SetupQuote, &f.ExpectedPayoff,
		&f.PayoffDocumentID, &f.PayoffTitle, &f.PayoffBlockID, &f.PayoffQuote, &f.PayoffDetected,
		&f.ResolvedAt, &f.CreatedAt, &f.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// ListForeshadowing returns threads of an owned project.
func (s *Service) ListForeshadowing(ctx context.Context, ownerID, projectID uuid.UUID, status string) ([]entity.Foreshadowing, error) {
	if _, err := s.projectKind(ctx, ownerID, projectID); err != nil {
		return nil, err
	}
	query := `SELECT ` + foreshadowColumns + ` ` + foreshadowFrom + ` WHERE f.project_id = $1`
	args := []any{projectID}
	if status != "" {
		switch status {
		case entity.ForeshadowCandidate, entity.ForeshadowOpen, entity.ForeshadowResolved, entity.ForeshadowDropped:
			args = append(args, status)
			query += ` AND f.status = $2`
		default:
			return nil, entity.BadRequest("invalid_request", "无效的伏笔状态")
		}
	}
	query += ` ORDER BY CASE f.status WHEN 'candidate' THEN 0 WHEN 'open' THEN 1 WHEN 'resolved' THEN 2 ELSE 3 END, f.updated_at DESC`
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []entity.Foreshadowing{}
	for rows.Next() {
		f, err := scanForeshadow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, rows.Err()
}

func (s *Service) ownedForeshadow(ctx context.Context, ownerID, id uuid.UUID) (*entity.Foreshadowing, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+foreshadowColumns+` `+foreshadowFrom+`
		JOIN projects p ON p.id = f.project_id
		WHERE f.id = $1 AND p.owner_id = $2 AND p.deleted_at IS NULL`, id, ownerID)
	return scanForeshadow(row)
}

// ForeshadowInput creates a user-maintained thread.
type ForeshadowInput struct {
	Title           string
	Description     string
	SetupDocumentID *uuid.UUID
	SetupBlockID    string
	SetupQuote      string
	ExpectedPayoff  string
}

func (s *Service) checkDocInProject(ctx context.Context, projectID uuid.UUID, docID *uuid.UUID) error {
	if docID == nil {
		return nil
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM documents WHERE id = $1 AND project_id = $2 AND deleted_at IS NULL)`, *docID, projectID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return entity.BadRequest("invalid_request", "关联文档不存在")
	}
	return nil
}

// CreateForeshadowing adds a confirmed open thread.
func (s *Service) CreateForeshadowing(ctx context.Context, ownerID, projectID uuid.UUID, in ForeshadowInput) (*entity.Foreshadowing, error) {
	if _, err := s.projectKind(ctx, ownerID, projectID); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" || len([]rune(title)) > 160 {
		return nil, entity.BadRequest("invalid_request", "伏笔标题不能为空且不超过 160 字")
	}
	if err := s.checkDocInProject(ctx, projectID, in.SetupDocumentID); err != nil {
		return nil, err
	}
	row := s.pool.QueryRow(ctx, `INSERT INTO foreshadowing
		(project_id, title, description, status, source, verified, setup_document_id, setup_block_id, setup_quote, expected_payoff)
		VALUES ($1, $2, $3, 'open', 'user', true, $4, $5, $6, $7) RETURNING id`,
		projectID, title, strings.TrimSpace(in.Description), in.SetupDocumentID, strings.TrimSpace(in.SetupBlockID),
		strings.TrimSpace(in.SetupQuote), strings.TrimSpace(in.ExpectedPayoff))
	var id uuid.UUID
	if err := row.Scan(&id); err != nil {
		return nil, err
	}
	s.publish(projectID, events.Event{Type: "foreshadowing.changed"})
	return s.ownedForeshadow(ctx, ownerID, id)
}

// ForeshadowPatch updates selected fields.
type ForeshadowPatch struct {
	Title            *string
	Description      *string
	ExpectedPayoff   *string
	Status           *string
	PayoffDocumentID *uuid.UUID
	PayoffBlockID    *string
	PayoffQuote      *string
	PayoffDetected   *bool
}

// PatchForeshadowing updates one thread.
func (s *Service) PatchForeshadowing(ctx context.Context, ownerID, id uuid.UUID, patch ForeshadowPatch) (*entity.Foreshadowing, error) {
	f, err := s.ownedForeshadow(ctx, ownerID, id)
	if err != nil {
		return nil, err
	}
	if patch.Title != nil {
		t := strings.TrimSpace(*patch.Title)
		if t == "" || len([]rune(t)) > 160 {
			return nil, entity.BadRequest("invalid_request", "伏笔标题不能为空且不超过 160 字")
		}
		f.Title = t
	}
	if patch.Description != nil {
		f.Description = strings.TrimSpace(*patch.Description)
	}
	if patch.ExpectedPayoff != nil {
		f.ExpectedPayoff = strings.TrimSpace(*patch.ExpectedPayoff)
	}
	if patch.PayoffDocumentID != nil {
		if err := s.checkDocInProject(ctx, f.ProjectID, patch.PayoffDocumentID); err != nil {
			return nil, err
		}
		f.PayoffDocumentID = patch.PayoffDocumentID
	}
	if patch.PayoffBlockID != nil {
		f.PayoffBlockID = strings.TrimSpace(*patch.PayoffBlockID)
	}
	if patch.PayoffQuote != nil {
		f.PayoffQuote = strings.TrimSpace(*patch.PayoffQuote)
	}
	if patch.PayoffDetected != nil {
		f.PayoffDetected = *patch.PayoffDetected
	}
	if patch.Status != nil {
		switch *patch.Status {
		case entity.ForeshadowCandidate:
			f.Status = entity.ForeshadowCandidate
		case entity.ForeshadowOpen:
			f.Status = entity.ForeshadowOpen
			f.Verified = true
		case entity.ForeshadowResolved:
			f.Status = entity.ForeshadowResolved
			f.Verified = true
			now := time.Now()
			f.ResolvedAt = &now
		case entity.ForeshadowDropped:
			f.Status = entity.ForeshadowDropped
			f.Verified = true
		default:
			return nil, entity.BadRequest("invalid_request", "无效的伏笔状态")
		}
	}
	_, err = s.pool.Exec(ctx, `UPDATE foreshadowing SET title = $2, description = $3, expected_payoff = $4, status = $5,
			verified = $6, payoff_document_id = $7, payoff_block_id = $8, payoff_quote = $9, payoff_detected = $10,
			resolved_at = $11, updated_at = now() WHERE id = $1`,
		id, f.Title, f.Description, f.ExpectedPayoff, f.Status, f.Verified, f.PayoffDocumentID,
		f.PayoffBlockID, f.PayoffQuote, f.PayoffDetected, f.ResolvedAt)
	if err != nil {
		return nil, err
	}
	s.publish(f.ProjectID, events.Event{Type: "foreshadowing.changed"})
	return s.ownedForeshadow(ctx, ownerID, id)
}

// DeleteForeshadowing removes a thread.
func (s *Service) DeleteForeshadowing(ctx context.Context, ownerID, id uuid.UUID) error {
	f, err := s.ownedForeshadow(ctx, ownerID, id)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM foreshadowing WHERE id = $1`, id); err != nil {
		return err
	}
	s.publish(f.ProjectID, events.Event{Type: "foreshadowing.changed"})
	return nil
}

// ---- search ----

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func runeContainsFold(haystack, needle []rune) int {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return -1
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		ok := true
		for j := range needle {
			if unicode.ToLower(haystack[i+j]) != unicode.ToLower(needle[j]) {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

func makeSnippet(text, q string) string {
	runes := []rune(text)
	needle := []rune(q)
	idx := runeContainsFold(runes, needle)
	if idx < 0 {
		if len(runes) > 80 {
			return string(runes[:80]) + "…"
		}
		return text
	}
	start := idx - 28
	if start < 0 {
		start = 0
	}
	end := idx + len(needle) + 48
	if end > len(runes) {
		end = len(runes)
	}
	snippet := string(runes[start:end])
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(runes) {
		snippet = snippet + "…"
	}
	return snippet
}

// Search searches document text, titles and entities inside one owned project.
func (s *Service) Search(ctx context.Context, ownerID, projectID uuid.UUID, q string) (*entity.SearchResult, error) {
	if _, err := s.projectKind(ctx, ownerID, projectID); err != nil {
		return nil, err
	}
	q = strings.TrimSpace(q)
	out := &entity.SearchResult{Documents: []entity.SearchDocument{}, Entities: []entity.SearchEntity{}}
	if q == "" {
		return out, nil
	}
	pattern := "%" + escapeLike(q) + "%"

	rows, err := s.pool.Query(ctx, `SELECT id, title, kind, path, content_text FROM documents
		WHERE project_id = $1 AND deleted_at IS NULL
		AND (title ILIKE $2 ESCAPE '\' OR content_text ILIKE $2 ESCAPE '\')
		ORDER BY path COLLATE "C" LIMIT 30`, projectID, pattern)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var d entity.SearchDocument
		var text string
		if err := rows.Scan(&d.ID, &d.Title, &d.Kind, &d.Path, &text); err != nil {
			rows.Close()
			return nil, err
		}
		d.Snippet = makeSnippet(text, q)
		out.Documents = append(out.Documents, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	eRows, err := s.pool.Query(ctx, `SELECT id, name, kind, summary FROM entities
		WHERE project_id = $1 AND status IN ('pending','active')
		AND (name ILIKE $2 ESCAPE '\' OR summary ILIKE $2 ESCAPE '\'
			OR EXISTS (SELECT 1 FROM unnest(aliases) a WHERE a ILIKE $2 ESCAPE '\'))
		ORDER BY lower(name) LIMIT 20`, projectID, pattern)
	if err != nil {
		return nil, err
	}
	defer eRows.Close()
	for eRows.Next() {
		var e entity.SearchEntity
		if err := eRows.Scan(&e.ID, &e.Name, &e.Kind, &e.Summary); err != nil {
			return nil, err
		}
		out.Entities = append(out.Entities, e)
	}
	return out, eRows.Err()
}
