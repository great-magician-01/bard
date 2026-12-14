// Package document owns the document tree, save protocol, revisions and
// derived block/mention indexes.
package document

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/great-magician-01/bard/internal/editor"
	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/events"
	"github.com/great-magician-01/bard/internal/logger"
)

// Enqueuer is the job-queue surface the document service needs.
type Enqueuer interface {
	EnqueueExtract(ctx context.Context, projectID, documentID uuid.UUID, requestedBy *uuid.UUID, delay bool) (*entity.AIJob, error)
}

// Service implements document use cases.
type Service struct {
	pool  *pgxpool.Pool
	loc   *time.Location
	queue Enqueuer
	bus   *events.Bus
	log   *logger.Logger

	// hookMu guards untrashHook, which the composition root installs so a
	// restored subtree can refresh derived project data without this package
	// importing the consumer.
	hookMu      sync.RWMutex
	untrashHook func(projectID uuid.UUID)
}

// SetUntrashedHook installs a callback invoked after a subtree is restored.
func (s *Service) SetUntrashedHook(fn func(projectID uuid.UUID)) {
	s.hookMu.Lock()
	s.untrashHook = fn
	s.hookMu.Unlock()
}

func (s *Service) publishUntrashed(projectID uuid.UUID) {
	s.hookMu.RLock()
	hook := s.untrashHook
	s.hookMu.RUnlock()
	if hook != nil {
		hook(projectID)
	}
}

// New builds the document service.
func New(pool *pgxpool.Pool, loc *time.Location, queue Enqueuer, bus *events.Bus, log *logger.Logger) *Service {
	return &Service{pool: pool, loc: loc, queue: queue, bus: bus, log: log}
}

// CreateInput describes a new document.
type CreateInput struct {
	ProjectID uuid.UUID
	ParentID  *uuid.UUID
	Kind      string
	Title     string
	Content   json.RawMessage
}

// SaveResult is the outcome of a save, snapshot or restore call.
type SaveResult struct {
	Conflict      bool
	Unchanged     bool
	Rev           int
	ContentHash   string
	WordCount     int
	UpdatedAt     time.Time
	AnalysisState string
	CurrentRev    int
}

// MoveInput positions a document among a new parent's children.
type MoveInput struct {
	ParentID *uuid.UUID
	BeforeID *uuid.UUID
	AfterID  *uuid.UUID
}

// SnapshotResult describes a manual snapshot revision.
type SnapshotResult struct {
	RevisionID uuid.UUID
	Rev        int
	Label      string
	WordCount  int
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

func defaultTitle(kind string) string {
	switch kind {
	case entity.DocVolume:
		return "新卷"
	case entity.DocChapter:
		return "新章节"
	case entity.DocScene:
		return "新场景"
	case entity.DocPlot:
		return "主线"
	case entity.DocOutline:
		return "大纲"
	case entity.DocWorld:
		return "世界观"
	case entity.DocCharacter:
		return "人物设定"
	case entity.DocNumeric:
		return "数值设定"
	case entity.DocNote:
		return "备忘"
	default:
		return "未命名"
	}
}

func (s *Service) day() string { return time.Now().In(s.loc).Format("2006-01-02") }

func (s *Service) publish(projectID uuid.UUID, ev events.Event) {
	if s.bus != nil {
		ev.ProjectID = projectID.String()
		s.bus.Publish(projectID.String(), ev)
	}
}

// Create inserts a new document using the block template for its kind.
func (s *Service) Create(ctx context.Context, ownerID uuid.UUID, in CreateInput) (*entity.Document, error) {
	projectKind, settings, err := s.projectForOwner(ctx, s.pool, ownerID, in.ProjectID)
	if err != nil {
		return nil, err
	}
	if !entity.DocKindAllowed(projectKind, in.Kind) {
		return nil, entity.BadRequest("invalid_kind", "当前项目类型不支持该文档类型")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = defaultTitle(in.Kind)
	}
	if len([]rune(title)) > 200 {
		return nil, entity.BadRequest("invalid_request", "标题不超过 200 字")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	// Serialize tree mutations before reading sibling sort keys so two
	// concurrent creates cannot allocate the same key and path.
	if err := lockProject(ctx, tx, in.ProjectID); err != nil {
		return nil, err
	}

	parentPath := ""
	if in.ParentID != nil {
		var parentKind, parentPathDB string
		err := tx.QueryRow(ctx, `SELECT kind, path FROM documents WHERE id = $1 AND project_id = $2 AND deleted_at IS NULL`, *in.ParentID, in.ProjectID).Scan(&parentKind, &parentPathDB)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, entity.BadRequest("invalid_parent", "父节点不存在")
		}
		if err != nil {
			return nil, err
		}
		required := entity.AllowedParentKind(projectKind, in.Kind)
		if required == "" || parentKind != required {
			return nil, entity.BadRequest("invalid_parent", "该文档类型不能放在此节点下")
		}
		parentPath = parentPathDB
	}

	var lastKey string
	err = tx.QueryRow(ctx, `SELECT sort_key FROM documents
		WHERE project_id = $1 AND parent_id IS NOT DISTINCT FROM $2 AND deleted_at IS NULL
		ORDER BY sort_key COLLATE "C" DESC LIMIT 1`, in.ProjectID, in.ParentID).Scan(&lastKey)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	sortKey, err := editor.Between(lastKey, "")
	if err != nil {
		return nil, err
	}
	path := parentPath + "!" + sortKey

	rawContent := in.Content
	if len(strings.TrimSpace(string(rawContent))) == 0 || string(rawContent) == "null" {
		rawContent = editor.Template(in.Kind, title)
	}
	parsed, err := editor.ParseContent(rawContent)
	if err != nil {
		return nil, entity.BadRequest("invalid_content", "文档内容格式不正确")
	}
	wordCount := editor.WordCount(parsed.Text, settings.CountPunctuation)

	row := tx.QueryRow(ctx, `INSERT INTO documents
		(project_id, parent_id, kind, title, sort_key, path, content, content_text, content_hash, word_count)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING `+docColumns,
		in.ProjectID, in.ParentID, in.Kind, title, sortKey, path, parsed.Content, parsed.Text, parsed.Hash, wordCount)
	doc, err := scanDocument(row)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, entity.Conflict("tree_conflict", "目录结构已变化，请重试")
		}
		return nil, err
	}
	if err := rebuildDerived(ctx, tx, in.ProjectID, doc.ID, parsed, 0); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET updated_at = now() WHERE id = $1`, in.ProjectID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return doc, nil
}

// Get returns one owned document.
func (s *Service) Get(ctx context.Context, ownerID, docID uuid.UUID) (*entity.Document, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+prefixedDocColumns("d")+`
		FROM documents d JOIN projects p ON p.id = d.project_id
		WHERE d.id = $1 AND d.deleted_at IS NULL AND p.deleted_at IS NULL AND p.owner_id = $2`, docID, ownerID)
	doc, err := scanDocument(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	return doc, err
}

// Save applies the optimistic-concurrency save protocol.
func (s *Service) Save(ctx context.Context, ownerID, docID uuid.UUID, baseRev int, content json.RawMessage, source string, userID uuid.UUID) (*SaveResult, error) {
	if source == "" {
		source = entity.RevisionUser
	}
	if source != entity.RevisionUser && source != entity.RevisionAI {
		return nil, entity.BadRequest("invalid_request", "无效的保存来源")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	doc, projectKind, settings, err := lockOwnedDocument(ctx, tx, ownerID, docID)
	if err != nil {
		return nil, err
	}
	if baseRev != doc.CurrentRev {
		return &SaveResult{Conflict: true, CurrentRev: doc.CurrentRev, UpdatedAt: doc.UpdatedAt, Rev: doc.CurrentRev}, nil
	}
	parsed, err := editor.ParseContent(content)
	if err != nil {
		return nil, entity.BadRequest("invalid_content", "文档内容格式不正确")
	}
	wordCount := editor.WordCount(parsed.Text, settings.CountPunctuation)
	unchanged := parsed.Hash == doc.ContentHash
	if !unchanged {
		if inHash, e1 := editor.SemanticHash(content); e1 == nil {
			if curHash, e2 := editor.SemanticHash(doc.Content); e2 == nil && inHash == curHash {
				unchanged = true
			}
		}
	}
	if unchanged {
		return &SaveResult{Unchanged: true, Rev: doc.CurrentRev, ContentHash: doc.ContentHash, WordCount: doc.WordCount, UpdatedAt: doc.UpdatedAt, AnalysisState: doc.AnalysisState, CurrentRev: doc.CurrentRev}, nil
	}

	newRev := doc.CurrentRev + 1
	var updatedAt time.Time
	err = tx.QueryRow(ctx, `UPDATE documents SET content = $2, content_text = $3, content_hash = $4,
			word_count = $5, current_rev = $6, updated_at = now()
		WHERE id = $1 RETURNING updated_at`,
		docID, parsed.Content, parsed.Text, parsed.Hash, wordCount, newRev).Scan(&updatedAt)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO document_revisions
		(document_id, rev, content, content_text, content_hash, word_count, source, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		docID, newRev, parsed.Content, parsed.Text, parsed.Hash, wordCount, source, userID); err != nil {
		return nil, err
	}
	if delta := wordCount - doc.WordCount; delta > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO project_daily (project_id, day, words) VALUES ($1, $2::date, $3)
			ON CONFLICT (project_id, day) DO UPDATE SET words = project_daily.words + EXCLUDED.words`,
			doc.ProjectID, s.day(), delta); err != nil {
			return nil, err
		}
	}
	if err := rebuildDerived(ctx, tx, doc.ProjectID, docID, parsed, newRev); err != nil {
		return nil, err
	}
	if err := pruneAutoRevisions(ctx, tx, docID, 200); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET updated_at = now() WHERE id = $1`, doc.ProjectID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	result := &SaveResult{Rev: newRev, ContentHash: parsed.Hash, WordCount: wordCount, UpdatedAt: updatedAt, AnalysisState: doc.AnalysisState, CurrentRev: newRev}
	if result.AnalysisState == "" {
		result.AnalysisState = entity.AnalysisIdle
	}
	if entity.AutoExtract(projectKind, doc.Kind) && s.queue != nil {
		job, err := s.queue.EnqueueExtract(ctx, doc.ProjectID, docID, &userID, true)
		if err != nil {
			if s.log != nil {
				s.log.Error("enqueue extract failed", "error", err, "document_id", docID.String())
			}
		} else {
			if _, err := s.pool.Exec(ctx, `UPDATE documents SET analysis_state = 'queued' WHERE id = $1 AND current_rev = $2 AND analysis_state <> 'running'`, docID, newRev); err != nil && s.log != nil {
				s.log.Warn("mark analysis queued failed", "error", err, "document_id", docID.String())
			}
			result.AnalysisState = entity.AnalysisQueued
			s.publish(doc.ProjectID, events.Event{Type: "analysis.queued", DocumentID: docID.String(), Rev: newRev, JobID: job.ID.String(), Status: entity.JobQueued})
		}
	}
	s.publish(doc.ProjectID, events.Event{Type: "document.saved", DocumentID: docID.String(), Rev: newRev})
	return result, nil
}

// PatchMeta updates title and merges meta keys in one statement, so two
// concurrent patches of the same document cannot overwrite each other.
func (s *Service) PatchMeta(ctx context.Context, ownerID, docID uuid.UUID, title *string, rawMeta json.RawMessage) (*entity.Document, error) {
	var newTitle *string
	if title != nil {
		t := strings.TrimSpace(*title)
		if t == "" || len([]rune(t)) > 200 {
			return nil, entity.BadRequest("invalid_request", "标题不能为空且不超过 200 字")
		}
		newTitle = &t
	}
	patch, err := parseMetaPatch(rawMeta)
	if err != nil {
		return nil, entity.BadRequest("invalid_request", "meta 必须是 JSON 对象")
	}
	row := s.pool.QueryRow(ctx, `UPDATE documents d SET
			title = COALESCE($2::text, d.title),
			meta = (d.meta || $3::jsonb) - $4::text[],
			updated_at = now()
		FROM projects p
		WHERE d.id = $1 AND d.deleted_at IS NULL AND p.id = d.project_id
			AND p.deleted_at IS NULL AND p.owner_id = $5
		RETURNING `+prefixedDocColumns("d"),
		docID, newTitle, patch.updates, patch.removed, ownerID)
	updated, err := scanDocument(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	_, _ = s.pool.Exec(ctx, `UPDATE projects SET updated_at = now() WHERE id = $1`, updated.ProjectID)
	return updated, nil
}

// Move reparents and/or reorders a document, updating subtree paths.
func (s *Service) Move(ctx context.Context, ownerID, docID uuid.UUID, in MoveInput) (*entity.Document, error) {
	// Resolve the project first so the project lock is always taken before any
	// document row lock, which rules out lock-order deadlocks between moves.
	projectID, err := s.ownedProjectOf(ctx, ownerID, docID)
	if err != nil {
		return nil, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err := lockProject(ctx, tx, projectID); err != nil {
		return nil, err
	}
	doc, projectKind, _, err := lockOwnedDocument(ctx, tx, ownerID, docID)
	if err != nil {
		return nil, err
	}

	parentPath := ""
	if in.ParentID != nil {
		if *in.ParentID == docID {
			return nil, entity.BadRequest("invalid_parent", "不能把文档移动到自身之下")
		}
		var parentKind, pPath string
		err := tx.QueryRow(ctx, `SELECT kind, path FROM documents WHERE id = $1 AND project_id = $2 AND deleted_at IS NULL`, *in.ParentID, doc.ProjectID).Scan(&parentKind, &pPath)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, entity.BadRequest("invalid_parent", "父节点不存在")
		}
		if err != nil {
			return nil, err
		}
		required := entity.AllowedParentKind(projectKind, doc.Kind)
		if required == "" || parentKind != required {
			return nil, entity.BadRequest("invalid_parent", "该文档类型不能放在此节点下")
		}
		descendant, err := isDescendant(ctx, tx, doc.ProjectID, docID, *in.ParentID)
		if err != nil {
			return nil, err
		}
		if descendant {
			return nil, entity.BadRequest("invalid_parent", "不能把文档移动到自己的子节点下")
		}
		parentPath = pPath
	}

	rows, err := tx.Query(ctx, `SELECT id, sort_key FROM documents
		WHERE project_id = $1 AND parent_id IS NOT DISTINCT FROM $2 AND deleted_at IS NULL AND id <> $3
		ORDER BY sort_key COLLATE "C"`, doc.ProjectID, in.ParentID, docID)
	if err != nil {
		return nil, err
	}
	type sibling struct {
		id  uuid.UUID
		key string
	}
	var siblings []sibling
	for rows.Next() {
		var sb sibling
		if err := rows.Scan(&sb.id, &sb.key); err != nil {
			rows.Close()
			return nil, err
		}
		siblings = append(siblings, sb)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var prev, next string
	findIndex := func(id uuid.UUID) int {
		for i, sb := range siblings {
			if sb.id == id {
				return i
			}
		}
		return -1
	}
	switch {
	case in.BeforeID != nil:
		idx := findIndex(*in.BeforeID)
		if idx < 0 {
			return nil, entity.BadRequest("invalid_position", "目标位置不存在")
		}
		next = siblings[idx].key
		if idx > 0 {
			prev = siblings[idx-1].key
		}
	case in.AfterID != nil:
		idx := findIndex(*in.AfterID)
		if idx < 0 {
			return nil, entity.BadRequest("invalid_position", "目标位置不存在")
		}
		prev = siblings[idx].key
		if idx+1 < len(siblings) {
			next = siblings[idx+1].key
		}
	default:
		if len(siblings) > 0 {
			prev = siblings[len(siblings)-1].key
		}
	}
	newKey, err := editor.Between(prev, next)
	if err != nil {
		return nil, err
	}
	newPath := parentPath + "!" + newKey

	if _, err := tx.Exec(ctx, `UPDATE documents SET parent_id = $2, sort_key = $3, updated_at = now() WHERE id = $1`,
		docID, in.ParentID, newKey); err != nil {
		if isUniqueViolation(err) {
			return nil, entity.Conflict("tree_conflict", "目标位置已被占用，请重试")
		}
		return nil, err
	}
	if err := refreshSubtreePaths(ctx, tx, doc.ProjectID, docID, newPath); err != nil {
		if isUniqueViolation(err) {
			return nil, entity.Conflict("tree_conflict", "目标位置已被占用，请重试")
		}
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET updated_at = now() WHERE id = $1`, doc.ProjectID); err != nil {
		return nil, err
	}
	row := tx.QueryRow(ctx, `SELECT `+docColumns+` FROM documents WHERE id = $1`, docID)
	updated, err := scanDocument(row)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return updated, nil
}

// Delete moves a document and its subtree into the trash.
func (s *Service) Delete(ctx context.Context, ownerID, docID uuid.UUID) error {
	projectID, err := s.ownedProjectOf(ctx, ownerID, docID)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockProject(ctx, tx, projectID); err != nil {
		return err
	}
	// Re-read under the lock: a concurrent delete or untrash may have won.
	var live bool
	err = tx.QueryRow(ctx, `SELECT deleted_at IS NULL FROM documents WHERE id = $1 AND project_id = $2`, docID, projectID).Scan(&live)
	if errors.Is(err, pgx.ErrNoRows) {
		return entity.ErrNotFound
	}
	if err != nil {
		return err
	}
	if !live {
		return nil
	}
	if err := softDeleteSubtree(ctx, tx, projectID, docID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET updated_at = now() WHERE id = $1`, projectID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Untrash restores a trashed document subtree when its parent is not trashed.
func (s *Service) Untrash(ctx context.Context, ownerID, docID uuid.UUID) (*entity.Document, error) {
	var projectID uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT d.project_id FROM documents d JOIN projects p ON p.id = d.project_id
		WHERE d.id = $1 AND d.deleted_at IS NOT NULL AND p.deleted_at IS NULL AND p.owner_id = $2`, docID, ownerID).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err := lockProject(ctx, tx, projectID); err != nil {
		return nil, err
	}
	doc, err := scanDocument(tx.QueryRow(ctx, `SELECT `+docColumns+` FROM documents
		WHERE id = $1 AND project_id = $2 AND deleted_at IS NOT NULL FOR UPDATE`, docID, projectID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	parentPath := ""
	if doc.ParentID != nil {
		var parentDeleted bool
		if err := tx.QueryRow(ctx, `SELECT deleted_at IS NOT NULL, path FROM documents WHERE id = $1 AND project_id = $2`,
			*doc.ParentID, projectID).Scan(&parentDeleted, &parentPath); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, entity.BadRequest("invalid_parent", "父节点不存在")
			}
			return nil, err
		}
		if parentDeleted {
			return nil, entity.BadRequest("invalid_state", "父节点仍在回收站中，请先恢复父节点")
		}
	}

	// A sibling created while this subtree sat in the trash may own the stored
	// key, and the subtree itself may contain duplicate keys (a child deleted
	// before its parent can share a key with a newer sibling). Repair both
	// deterministically while every row is still trashed.
	rootKey, err := dedupeSubtreeSortKeys(ctx, tx, projectID, docID)
	if err != nil {
		return nil, err
	}

	// Rewrite the still-trashed subtree first: paths only enter the live unique
	// index once deleted_at is cleared, so there is no collision window.
	if err := rewriteSubtreePaths(ctx, tx, projectID, docID, parentPath+"!"+rootKey, false); err != nil {
		if isUniqueViolation(err) {
			return nil, entity.Conflict("tree_conflict", "恢复位置已被占用，请重试")
		}
		return nil, err
	}
	if err := restoreSubtree(ctx, tx, projectID, docID); err != nil {
		if isUniqueViolation(err) {
			return nil, entity.Conflict("tree_conflict", "恢复位置已被占用，请重试")
		}
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET updated_at = now() WHERE id = $1`, projectID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	// A restored subtree can add scenes back to a script project; the hook lets
	// the composition root refresh derived findings without coupling packages.
	s.publishUntrashed(projectID)
	return s.Get(ctx, ownerID, docID)
}

// Tree returns the binder tree (or the trash as a flat list).
func (s *Service) Tree(ctx context.Context, ownerID, projectID uuid.UUID, trash bool) ([]*entity.TreeNode, error) {
	if _, _, err := s.projectForOwner(ctx, s.pool, ownerID, projectID); err != nil {
		return nil, err
	}
	condition := "d.deleted_at IS NULL"
	if trash {
		condition = "d.deleted_at IS NOT NULL"
	}
	rows, err := s.pool.Query(ctx, `SELECT `+prefixedDocColumns("d")+`,
			(SELECT count(*) FROM ai_findings f WHERE f.document_id = d.id AND f.status = 'open')
		FROM documents d WHERE d.project_id = $1 AND `+condition+` ORDER BY d.path COLLATE "C"`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var flat []*entity.TreeNode
	for rows.Next() {
		node := &entity.TreeNode{}
		if err := scanDocumentWith(rows, &node.Document, &node.OpenFindings); err != nil {
			return nil, err
		}
		flat = append(flat, node)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if trash {
		return flat, nil
	}
	byID := map[uuid.UUID]*entity.TreeNode{}
	for _, n := range flat {
		byID[n.ID] = n
	}
	var roots []*entity.TreeNode
	for _, n := range flat {
		if n.ParentID != nil {
			if parent, ok := byID[*n.ParentID]; ok {
				parent.Children = append(parent.Children, n)
				continue
			}
		}
		roots = append(roots, n)
	}
	return roots, nil
}

// Revisions lists revisions newest first without content payloads.
func (s *Service) Revisions(ctx context.Context, ownerID, docID uuid.UUID, beforeRev int, limit int) ([]entity.Revision, error) {
	if _, err := s.Get(ctx, ownerID, docID); err != nil {
		return nil, err
	}
	if limit < 1 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `SELECT id, document_id, rev, content_text, content_hash, word_count, source, label, created_by, created_at
		FROM document_revisions WHERE document_id = $1 AND ($2 <= 0 OR rev < $2)
		ORDER BY rev DESC LIMIT $3`, docID, beforeRev, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []entity.Revision{}
	for rows.Next() {
		var r entity.Revision
		if err := rows.Scan(&r.ID, &r.DocumentID, &r.Rev, &r.ContentText, &r.ContentHash, &r.WordCount,
			&r.Source, &r.Label, &r.CreatedBy, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetRevision loads one full revision belonging to an owned document.
func (s *Service) GetRevision(ctx context.Context, ownerID, revisionID uuid.UUID) (*entity.Revision, error) {
	var r entity.Revision
	var content []byte
	err := s.pool.QueryRow(ctx, `SELECT r.id, r.document_id, r.rev, r.content, r.content_text, r.content_hash, r.word_count,
			r.source, r.label, r.created_by, r.created_at
		FROM document_revisions r JOIN documents d ON d.id = r.document_id JOIN projects p ON p.id = d.project_id
		WHERE r.id = $1 AND p.owner_id = $2 AND p.deleted_at IS NULL`, revisionID, ownerID).
		Scan(&r.ID, &r.DocumentID, &r.Rev, &content, &r.ContentText, &r.ContentHash, &r.WordCount,
			&r.Source, &r.Label, &r.CreatedBy, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.Content = json.RawMessage(content)
	return &r, nil
}

// Snapshot creates a labeled revision of the current content.
func (s *Service) Snapshot(ctx context.Context, ownerID, docID uuid.UUID, label string, userID uuid.UUID) (*SnapshotResult, error) {
	label = strings.TrimSpace(label)
	if label == "" || len([]rune(label)) > 80 {
		return nil, entity.BadRequest("invalid_request", "快照标签不能为空且不超过 80 字")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	doc, _, _, err := lockOwnedDocument(ctx, tx, ownerID, docID)
	if err != nil {
		return nil, err
	}
	newRev := doc.CurrentRev + 1
	res := &SnapshotResult{Rev: newRev, Label: label, WordCount: doc.WordCount}
	err = tx.QueryRow(ctx, `INSERT INTO document_revisions
		(document_id, rev, content, content_text, content_hash, word_count, source, label, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, 'user', $7, $8) RETURNING id, created_at`,
		docID, newRev, doc.Content, doc.ContentText, doc.ContentHash, doc.WordCount, label, userID).Scan(&res.RevisionID, &res.CreatedAt)
	if err != nil {
		return nil, err
	}
	if err := tx.QueryRow(ctx, `UPDATE documents SET current_rev = $2, updated_at = now() WHERE id = $1 RETURNING updated_at`, docID, newRev).Scan(&res.UpdatedAt); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return res, nil
}

// Restore copies an old revision into a new revision with source restore.
func (s *Service) Restore(ctx context.Context, ownerID, docID, revisionID uuid.UUID, baseRev *int, userID uuid.UUID) (*SaveResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	doc, projectKind, settings, err := lockOwnedDocument(ctx, tx, ownerID, docID)
	if err != nil {
		return nil, err
	}
	if baseRev != nil && *baseRev != doc.CurrentRev {
		return &SaveResult{Conflict: true, CurrentRev: doc.CurrentRev, UpdatedAt: doc.UpdatedAt, Rev: doc.CurrentRev}, nil
	}
	var oldContent []byte
	err = tx.QueryRow(ctx, `SELECT content FROM document_revisions WHERE id = $1 AND document_id = $2`, revisionID, docID).Scan(&oldContent)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.NotFound("版本不存在")
	}
	if err != nil {
		return nil, err
	}
	parsed, err := editor.ParseContent(oldContent)
	if err != nil {
		return nil, entity.BadRequest("invalid_content", "历史版本内容损坏")
	}
	wordCount := editor.WordCount(parsed.Text, settings.CountPunctuation)
	newRev := doc.CurrentRev + 1
	var updatedAt time.Time
	err = tx.QueryRow(ctx, `UPDATE documents SET content = $2, content_text = $3, content_hash = $4,
			word_count = $5, current_rev = $6, updated_at = now()
		WHERE id = $1 RETURNING updated_at`,
		docID, parsed.Content, parsed.Text, parsed.Hash, wordCount, newRev).Scan(&updatedAt)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO document_revisions
		(document_id, rev, content, content_text, content_hash, word_count, source, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, 'restore', $7)`,
		docID, newRev, parsed.Content, parsed.Text, parsed.Hash, wordCount, userID); err != nil {
		return nil, err
	}
	if err := rebuildDerived(ctx, tx, doc.ProjectID, docID, parsed, newRev); err != nil {
		return nil, err
	}
	if err := pruneAutoRevisions(ctx, tx, docID, 200); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET updated_at = now() WHERE id = $1`, doc.ProjectID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	result := &SaveResult{Rev: newRev, ContentHash: parsed.Hash, WordCount: wordCount, UpdatedAt: updatedAt, AnalysisState: entity.AnalysisIdle, CurrentRev: newRev}
	if entity.AutoExtract(projectKind, doc.Kind) && s.queue != nil {
		if _, err := s.queue.EnqueueExtract(ctx, doc.ProjectID, docID, &userID, true); err == nil {
			_, _ = s.pool.Exec(ctx, `UPDATE documents SET analysis_state = 'queued' WHERE id = $1 AND current_rev = $2`, docID, newRev)
			result.AnalysisState = entity.AnalysisQueued
		} else if s.log != nil {
			s.log.Error("enqueue extract after restore failed", "error", err, "document_id", docID.String())
		}
	}
	s.publish(doc.ProjectID, events.Event{Type: "document.saved", DocumentID: docID.String(), Rev: newRev})
	return result, nil
}

// Analyze queues extraction for any owned document immediately.
func (s *Service) Analyze(ctx context.Context, ownerID, docID, userID uuid.UUID) (*entity.AIJob, error) {
	doc, err := s.Get(ctx, ownerID, docID)
	if err != nil {
		return nil, err
	}
	if s.queue == nil {
		return nil, entity.BadRequest("ai_unavailable", "任务队列未启用")
	}
	job, err := s.queue.EnqueueExtract(ctx, doc.ProjectID, docID, &userID, false)
	if err != nil {
		return nil, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE documents SET analysis_state = 'queued' WHERE id = $1 AND analysis_state <> 'running'`, docID); err != nil {
		return nil, err
	}
	s.publish(doc.ProjectID, events.Event{Type: "analysis.queued", DocumentID: docID.String(), Rev: doc.CurrentRev, JobID: job.ID.String(), Status: entity.JobQueued})
	return job, nil
}
