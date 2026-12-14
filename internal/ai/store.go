package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/great-magician-01/bard/internal/entity"
)

type store struct {
	pool *pgxpool.Pool
}

type rowScanner interface{ Scan(dest ...any) error }

type docInfo struct {
	ID          uuid.UUID
	ProjectID   uuid.UUID
	Kind        string
	Title       string
	Text        string
	Path        string
	Rev         int
	ProjectKind string
	ProjectName string
	Settings    entity.ProjectSettings
}

const docInfoQuery = `SELECT d.id, d.project_id, d.kind, d.title, d.content_text, d.path, d.current_rev,
	p.kind, p.name, p.settings
	FROM documents d JOIN projects p ON p.id = d.project_id
	WHERE d.id = $1 AND d.deleted_at IS NULL AND p.deleted_at IS NULL`

func scanDocInfo(row rowScanner) (*docInfo, error) {
	var d docInfo
	var raw []byte
	err := row.Scan(&d.ID, &d.ProjectID, &d.Kind, &d.Title, &d.Text, &d.Path, &d.Rev, &d.ProjectKind, &d.ProjectName, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.Settings = entity.ParseSettings(raw)
	return &d, nil
}

func (st *store) docForAI(ctx context.Context, docID uuid.UUID) (*docInfo, error) {
	return scanDocInfo(st.pool.QueryRow(ctx, docInfoQuery, docID))
}

func (st *store) ownedDocForAI(ctx context.Context, ownerID, docID uuid.UUID) (*docInfo, error) {
	return scanDocInfo(st.pool.QueryRow(ctx, docInfoQuery+` AND p.owner_id = $2`, docID, ownerID))
}

func (st *store) loadEntities(ctx context.Context, projectID uuid.UUID) ([]entity.Entity, error) {
	rows, err := st.pool.Query(ctx, `SELECT id, kind, name, aliases, summary, attributes, source, status, verified,
			confidence, origin_document_id, created_at, updated_at
		FROM entities WHERE project_id = $1 AND status IN ('pending','active') ORDER BY kind, lower(name)`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entity.Entity
	for rows.Next() {
		var e entity.Entity
		var attrs []byte
		if err := rows.Scan(&e.ID, &e.Kind, &e.Name, &e.Aliases, &e.Summary, &attrs, &e.Source, &e.Status,
			&e.Verified, &e.Confidence, &e.OriginDocumentID, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		e.ProjectID = projectID
		e.Attributes = map[string]any{}
		if len(attrs) > 0 {
			_ = json.Unmarshal(attrs, &e.Attributes)
		}
		if e.Aliases == nil {
			e.Aliases = []string{}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// blockLines renders the document blocks with [block_id] markers for prompts.
func (st *store) blockLines(ctx context.Context, docID uuid.UUID) (string, map[string]int, error) {
	rows, err := st.pool.Query(ctx, `SELECT block_id, ord, type, text, speaker_name, COALESCE(condition, '')
		FROM document_blocks WHERE document_id = $1 ORDER BY ord`, docID)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	ord := map[string]int{}
	var lines []string
	for rows.Next() {
		var blockID, typ, text, speaker, cond string
		var n int
		if err := rows.Scan(&blockID, &n, &typ, &text, &speaker, &cond); err != nil {
			return "", nil, err
		}
		ord[blockID] = n
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		line := "[" + blockID + "] " + text
		switch typ {
		case "dialogue":
			if speaker != "" {
				line = "[" + blockID + "] " + speaker + "：" + text
			}
		case "choice_option":
			line = "[" + blockID + "] 选项：" + text
			if cond != "" {
				line += "（条件：" + cond + "）"
			}
		case "scene_heading":
			line = "[" + blockID + "] 场景：" + text
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), ord, rows.Err()
}

func (st *store) dictHints(ctx context.Context, docID uuid.UUID) (string, error) {
	rows, err := st.pool.Query(ctx, `SELECT e.name, em.block_id, em.quote
		FROM entity_mentions em JOIN entities e ON e.id = em.entity_id
		WHERE em.document_id = $1 AND em.origin = 'dict' ORDER BY e.name, em.id LIMIT 80`, docID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	grouped := map[string][]string{}
	var order []string
	for rows.Next() {
		var name, blockID, quote string
		if err := rows.Scan(&name, &blockID, &quote); err != nil {
			return "", err
		}
		if _, ok := grouped[name]; !ok {
			order = append(order, name)
		}
		grouped[name] = append(grouped[name], blockID+":"+quote)
	}
	var lines []string
	for _, name := range order {
		lines = append(lines, "- "+name+" 出现在 "+strings.Join(grouped[name], "；"))
	}
	if len(lines) == 0 {
		return "（无）", rows.Err()
	}
	return strings.Join(lines, "\n"), rows.Err()
}

type foreshadowRow struct {
	ID             uuid.UUID
	Title          string
	Description    string
	ExpectedPayoff string
	Status         string
	Source         string
}

func (st *store) openForeshadowing(ctx context.Context, projectID uuid.UUID) ([]foreshadowRow, error) {
	rows, err := st.pool.Query(ctx, `SELECT id, title, description, expected_payoff, status, source
		FROM foreshadowing WHERE project_id = $1 AND status IN ('open','candidate') ORDER BY created_at`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []foreshadowRow
	for rows.Next() {
		var f foreshadowRow
		if err := rows.Scan(&f.ID, &f.Title, &f.Description, &f.ExpectedPayoff, &f.Status, &f.Source); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func formatForeshadow(rows []foreshadowRow) string {
	var lines []string
	for _, f := range rows {
		line := "- id=" + f.ID.String() + "「" + f.Title + "」"
		if f.Status == entity.ForeshadowCandidate {
			line += "（候选）"
		}
		if f.Description != "" {
			line += "：" + f.Description
		}
		if f.ExpectedPayoff != "" {
			line += "；预期回收：" + f.ExpectedPayoff
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "（无）"
	}
	return strings.Join(lines, "\n")
}

type factRow struct {
	EntityID   uuid.UUID
	EntityName string
	FactType   string
	Content    string
	DocTitle   string
	BlockOrd   int
	Verified   bool
	Confidence *float64
}

func (st *store) factsBefore(ctx context.Context, projectID uuid.UUID, docPath string, limit int) ([]factRow, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := st.pool.Query(ctx, `SELECT f.entity_id, e.name, f.fact_type, f.content, d.title, f.block_ord, f.verified, f.confidence
		FROM entity_facts f JOIN entities e ON e.id = f.entity_id JOIN documents d ON d.id = f.document_id
		WHERE f.project_id = $1 AND d.deleted_at IS NULL AND d.kind IN ('chapter','scene')
		AND (d.path COLLATE "C") < ($2 COLLATE "C")
		ORDER BY d.path COLLATE "C", f.block_ord, f.created_at LIMIT $3`, projectID, docPath, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []factRow
	for rows.Next() {
		var f factRow
		if err := rows.Scan(&f.EntityID, &f.EntityName, &f.FactType, &f.Content, &f.DocTitle, &f.BlockOrd, &f.Verified, &f.Confidence); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func formatFacts(rows []factRow) string {
	var lines []string
	for _, f := range rows {
		mark := ""
		if f.Verified {
			mark = "（已确认）"
		}
		lines = append(lines, fmt.Sprintf("- [%s] %s · %s：%s%s", f.DocTitle, f.EntityName, f.FactType, f.Content, mark))
	}
	return strings.Join(lines, "\n")
}

func (st *store) mentionedEntityIDs(ctx context.Context, docID uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := st.pool.Query(ctx, `SELECT DISTINCT entity_id FROM entity_mentions WHERE document_id = $1`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (st *store) priorSummaries(ctx context.Context, projectID uuid.UUID, docPath string, limit int) (string, error) {
	rows, err := st.pool.Query(ctx, `SELECT d.title, s.summary FROM document_summaries s JOIN documents d ON d.id = s.document_id
		WHERE s.project_id = $1 AND d.deleted_at IS NULL AND d.kind IN ('chapter','scene')
		AND (d.path COLLATE "C") < ($2 COLLATE "C")
		ORDER BY d.path COLLATE "C" DESC LIMIT $3`, projectID, docPath, limit)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var title, summary string
		if err := rows.Scan(&title, &summary); err != nil {
			return "", err
		}
		lines = append([]string{title + "：" + summary}, lines...)
	}
	return strings.Join(lines, "\n"), rows.Err()
}

func (st *store) prevDocTail(ctx context.Context, projectID uuid.UUID, docPath string, maxRunes int) (string, error) {
	var text string
	err := st.pool.QueryRow(ctx, `SELECT content_text FROM documents
		WHERE project_id = $1 AND deleted_at IS NULL AND kind IN ('chapter','scene')
		AND (path COLLATE "C") < ($2 COLLATE "C")
		ORDER BY path COLLATE "C" DESC LIMIT 1`, projectID, docPath).Scan(&text)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	runes := []rune(text)
	if len(runes) > maxRunes {
		text = string(runes[len(runes)-maxRunes:])
	}
	return text, nil
}

// entityCards formats entity cards with attribute labels.
func entityCards(spec entity.KindSpec, entities []entity.Entity, withID bool) string {
	labels := map[string]map[string]string{}
	for _, ek := range spec.EntityKinds {
		m := map[string]string{}
		for _, fld := range ek.Fields {
			m[fld.Key] = fld.Label
		}
		labels[ek.Kind] = m
	}
	var b strings.Builder
	for _, e := range entities {
		line := "- " + e.Name + "（" + e.Kind
		if withID {
			line += "，id=" + e.ID.String()
		}
		line += "）"
		if len(e.Aliases) > 0 {
			line += " 别名：" + strings.Join(e.Aliases, "、")
		}
		if e.Summary != "" {
			line += "：" + e.Summary
		}
		var attrs []string
		for key, val := range e.Attributes {
			text := attrToString(val)
			if text == "" {
				continue
			}
			label := key
			if l, ok := labels[e.Kind][key]; ok {
				label = l
			}
			attrs = append(attrs, label+"="+text)
		}
		if len(attrs) > 0 {
			line += "；" + strings.Join(attrs, "；")
		}
		b.WriteString(line)
		b.WriteString("\n")
	}
	return b.String()
}

func attrToString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprintf("%v", x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}
