package plot

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/logger"
	reviewservice "github.com/great-magician-01/bard/internal/service/review"
)

// Service loads plot graphs and stores rule findings.
type Service struct {
	pool      *pgxpool.Pool
	review    *reviewservice.Service
	log       *logger.Logger
	scheduler *validationScheduler
}

// New builds the plot service.
func New(pool *pgxpool.Pool, review *reviewservice.Service, log *logger.Logger) *Service {
	s := &Service{pool: pool, review: review, log: log}
	s.scheduler = newValidationScheduler(revalidateDebounce, revalidateTimeout, s.Revalidate, func(err error) {
		if log != nil {
			log.Warn("plot revalidation failed", "error", err)
		}
	})
	return s
}

// querier is the read surface shared by the pool and a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// PlotNode is one scene card on the graph.
type PlotNode struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Path          string   `json:"path"`
	Order         int      `json:"order"`
	IsStart       bool     `json:"is_start"`
	IsEnding      bool     `json:"is_ending"`
	Unreachable   bool     `json:"unreachable"`
	DeadEnd       bool     `json:"dead_end"`
	Preview       string   `json:"preview"`
	DialogueCount int      `json:"dialogue_count"`
	OptionCount   int      `json:"option_count"`
	FindingCount  int      `json:"finding_count"`
	X             *float64 `json:"x,omitempty"`
	Y             *float64 `json:"y,omitempty"`
}

// PlotEdge is one option-derived transition.
type PlotEdge struct {
	ID        string `json:"id"`
	Source    string `json:"source"`
	Target    string `json:"target"`
	Label     string `json:"label"`
	Condition string `json:"condition"`
	BlockID   string `json:"block_id"`
}

// PlotVariable is one variable entity shown in the variable panel.
type PlotVariable struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Default     string `json:"default"`
	Description string `json:"description"`
}

// PlotFinding is one open rule finding shown on the plot page.
type PlotFinding struct {
	ID            string `json:"id"`
	DocumentID    string `json:"document_id"`
	DocumentTitle string `json:"document_title"`
	Category      string `json:"category"`
	Severity      string `json:"severity"`
	BlockID       string `json:"block_id"`
	Title         string `json:"title"`
	Message       string `json:"message"`
}

// PlotStats summarizes a graph.
type PlotStats struct {
	Scenes      int `json:"scenes"`
	Edges       int `json:"edges"`
	Branches    int `json:"branches"`
	Endings     int `json:"endings"`
	Unreachable int `json:"unreachable"`
	DeadEnds    int `json:"dead_ends"`
	Findings    int `json:"findings"`
}

// PlotView is the complete payload of GET /projects/:id/plot.
type PlotView struct {
	ProjectID string         `json:"project_id"`
	Nodes     []PlotNode     `json:"nodes"`
	Edges     []PlotEdge     `json:"edges"`
	Variables []PlotVariable `json:"variables"`
	Findings  []PlotFinding  `json:"findings"`
	Stats     PlotStats      `json:"stats"`
}

type sceneRow struct {
	id      uuid.UUID
	title   string
	path    string
	meta    json.RawMessage
	rev     int
	preview string
}

func (s *Service) loadInput(ctx context.Context, q querier, projectID uuid.UUID) (Input, []sceneRow, error) {
	var in Input
	rows, err := q.Query(ctx, `SELECT id, title, path, meta, current_rev FROM documents
		WHERE project_id = $1 AND kind = 'scene' AND deleted_at IS NULL ORDER BY path COLLATE "C"`, projectID)
	if err != nil {
		return in, nil, err
	}
	var sceneRows []sceneRow
	sceneIndex := map[uuid.UUID]int{}
	for rows.Next() {
		sr := sceneRow{}
		var meta []byte
		if err := rows.Scan(&sr.id, &sr.title, &sr.path, &meta, &sr.rev); err != nil {
			rows.Close()
			return in, nil, err
		}
		sr.meta = json.RawMessage(meta)
		sc := Scene{
			ID:     sr.id,
			Title:  sr.title,
			Path:   sr.path,
			Start:  entity.MetaBool(sr.meta, "start"),
			Ending: entity.MetaBool(sr.meta, "ending"),
			Writes: map[string]bool{},
		}
		sceneIndex[sr.id] = len(in.Scenes)
		in.Scenes = append(in.Scenes, sc)
		in.Order = append(in.Order, sr.id)
		sceneRows = append(sceneRows, sr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return in, nil, err
	}
	if len(in.Scenes) == 0 {
		return in, sceneRows, nil
	}

	bRows, err := q.Query(ctx, `SELECT b.document_id, b.block_id, b.ord, b.type, b.text, b.speaker_name,
			b.speaker_entity_id, b.target_document_id, COALESCE(b.condition, '')
		FROM document_blocks b JOIN documents d ON d.id = b.document_id
		WHERE d.project_id = $1 AND d.deleted_at IS NULL AND d.kind = 'scene'
		ORDER BY d.path COLLATE "C", b.ord`, projectID)
	if err != nil {
		return in, nil, err
	}
	for bRows.Next() {
		var docID uuid.UUID
		var blockID, typ, text, speakerName, condition string
		var ord int
		var speakerID, targetID *uuid.UUID
		if err := bRows.Scan(&docID, &blockID, &ord, &typ, &text, &speakerName, &speakerID, &targetID, &condition); err != nil {
			bRows.Close()
			return in, nil, err
		}
		idx, ok := sceneIndex[docID]
		if !ok {
			continue
		}
		switch typ {
		case "dialogue":
			in.Dialogues = append(in.Dialogues, Dialogue{DocumentID: docID, BlockID: blockID, Speaker: speakerName})
			in.Scenes[idx].DialogueCount++
			if sceneRows[idx].preview == "" && strings.TrimSpace(text) != "" {
				sceneRows[idx].preview = strings.TrimSpace(text)
			}
		case "choice_option":
			target := ""
			if targetID != nil {
				target = targetID.String()
			}
			in.Options = append(in.Options, Option{SourceID: docID, BlockID: blockID, Label: text, TargetID: target, Condition: condition})
		case "stage":
			if names, ok := ParseAssignments(text); ok {
				for _, n := range names {
					in.Scenes[idx].Writes[n] = true
				}
			}
		case "paragraph", "narration":
			if sceneRows[idx].preview == "" && strings.TrimSpace(text) != "" {
				sceneRows[idx].preview = strings.TrimSpace(text)
			}
		}
	}
	bRows.Close()
	if err := bRows.Err(); err != nil {
		return in, nil, err
	}

	cRows, err := q.Query(ctx, `SELECT name, aliases FROM entities
		WHERE project_id = $1 AND kind = 'character' AND status IN ('pending','active')`, projectID)
	if err != nil {
		return in, nil, err
	}
	for cRows.Next() {
		var name string
		var aliases []string
		if err := cRows.Scan(&name, &aliases); err != nil {
			cRows.Close()
			return in, nil, err
		}
		in.Characters = append(in.Characters, name)
		in.Characters = append(in.Characters, aliases...)
	}
	cRows.Close()
	if err := cRows.Err(); err != nil {
		return in, nil, err
	}

	vRows, err := q.Query(ctx, `SELECT name, attributes FROM entities
		WHERE project_id = $1 AND kind = 'variable' AND status IN ('pending','active') ORDER BY lower(name)`, projectID)
	if err != nil {
		return in, nil, err
	}
	for vRows.Next() {
		var name string
		var attrsRaw []byte
		if err := vRows.Scan(&name, &attrsRaw); err != nil {
			vRows.Close()
			return in, nil, err
		}
		attrs := map[string]any{}
		_ = json.Unmarshal(attrsRaw, &attrs)
		vt, _ := attrs["type"].(string)
		in.Variables = append(in.Variables, Variable{Name: name, Type: vt})
	}
	vRows.Close()
	if err := vRows.Err(); err != nil {
		return in, nil, err
	}
	return in, sceneRows, nil
}

func (s *Service) ownedGameProject(ctx context.Context, ownerID, projectID uuid.UUID) error {
	var kind string
	err := s.pool.QueryRow(ctx, `SELECT kind FROM projects WHERE id = $1 AND owner_id = $2 AND deleted_at IS NULL`, projectID, ownerID).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return entity.ErrNotFound
	}
	if err != nil {
		return err
	}
	if kind != entity.ProjectGame {
		return entity.BadRequest("invalid_request", "只有游戏脚本项目有剧情图")
	}
	return nil
}

// plotRevalidateLock namespaces the advisory lock that serializes rule
// revalidation. It is deliberately separate from the document tree lock so a
// long validation never blocks Create/Move/Delete.
const plotRevalidateLock = "bard-plot-revalidate"

// Revalidate runs static validation for every scene and numeric sheet and
// stores the rule findings in one REPEATABLE READ transaction, so every read
// sees the same snapshot and a failure halfway cannot leave a project with
// only part of its findings refreshed. Validation is serialized per project by
// its own advisory lock; it never takes the document tree lock. Projects that
// are not game scripts are ignored.
func (s *Service) Revalidate(ctx context.Context, projectID uuid.UUID) error {
	// The lock is session scoped and taken on the connection that also runs the
	// transaction: unlike pg_advisory_xact_lock it is acquired before the
	// snapshot, so a run always sees what the previous run committed, and it
	// cannot deadlock against a writer holding the tree lock.
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtext($1::text), hashtext($2::text))`,
		plotRevalidateLock, projectID); err != nil {
		return err
	}
	defer func() {
		// Unlock with a detached context so a canceled request cannot leak the
		// session lock back into the pool.
		unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock(hashtext($1::text), hashtext($2::text))`,
			plotRevalidateLock, projectID)
	}()

	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var kind string
	err = tx.QueryRow(ctx, `SELECT kind FROM projects WHERE id = $1 AND deleted_at IS NULL`, projectID).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return entity.ErrNotFound
	}
	if err != nil {
		return err
	}
	if kind != entity.ProjectGame {
		return nil
	}
	in, sceneRows, err := s.loadInput(ctx, tx, projectID)
	if err != nil {
		return err
	}
	candidates := Validate(in)
	grouped := map[uuid.UUID][]entity.FindingCandidate{}
	for _, c := range candidates {
		grouped[c.DocumentID] = append(grouped[c.DocumentID], entity.FindingCandidate{
			Category: c.Category, Severity: c.Severity, BlockID: c.BlockID, Quote: c.Quote,
			Title: c.Title, Message: c.Message, Suggestion: c.Suggestion,
		})
	}
	categories := []string{"branch", "variable", "speaker"}
	for _, sr := range sceneRows {
		if err := s.review.ReplaceFindingsTx(ctx, tx, projectID, sr.id, entity.FindingSourceRule, categories, sr.rev, grouped[sr.id], nil); err != nil {
			return err
		}
	}
	if err := s.review.RefreshNumericProjectTx(ctx, tx, projectID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// GetPlot returns the derived graph, variables, validation findings and stats.
// Reading never writes: findings are refreshed by ScheduleRevalidate after a
// save and synchronously by the manual validate endpoint.
func (s *Service) GetPlot(ctx context.Context, ownerID, projectID uuid.UUID) (*PlotView, error) {
	if err := s.ownedGameProject(ctx, ownerID, projectID); err != nil {
		return nil, err
	}
	in, sceneRows, err := s.loadInput(ctx, s.pool, projectID)
	if err != nil {
		return nil, err
	}
	view := &PlotView{ProjectID: projectID.String(), Nodes: []PlotNode{}, Edges: []PlotEdge{}, Variables: []PlotVariable{}, Findings: []PlotFinding{}}
	sceneSet := map[uuid.UUID]bool{}
	for _, sc := range in.Scenes {
		sceneSet[sc.ID] = true
	}
	start := uuid.Nil
	for _, id := range in.Order {
		for _, sc := range in.Scenes {
			if sc.ID == id && sc.Start {
				start = id
				break
			}
		}
		if start != uuid.Nil {
			break
		}
	}
	if start == uuid.Nil && len(in.Order) > 0 {
		start = in.Order[0]
	}
	outgoing := map[uuid.UUID]int{}
	adjacency := map[uuid.UUID][]uuid.UUID{}
	for _, opt := range in.Options {
		if !sceneSet[opt.SourceID] || opt.TargetID == "" {
			continue
		}
		tid, err := uuid.Parse(opt.TargetID)
		if err != nil || !sceneSet[tid] {
			continue
		}
		view.Edges = append(view.Edges, PlotEdge{
			ID: opt.SourceID.String() + ":" + opt.BlockID, Source: opt.SourceID.String(), Target: tid.String(),
			Label: opt.Label, Condition: opt.Condition, BlockID: opt.BlockID,
		})
		outgoing[opt.SourceID]++
		adjacency[opt.SourceID] = append(adjacency[opt.SourceID], tid)
	}
	reachable := map[uuid.UUID]bool{}
	if start != uuid.Nil {
		queue := []uuid.UUID{start}
		reachable[start] = true
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, next := range adjacency[cur] {
				if !reachable[next] {
					reachable[next] = true
					queue = append(queue, next)
				}
			}
		}
	}

	findingCounts := map[uuid.UUID]int{}
	fRows, err := s.pool.Query(ctx, `SELECT f.id, f.document_id, COALESCE(d.title, ''), f.category, f.severity, f.block_id, f.title, f.message
		FROM ai_findings f JOIN documents d ON d.id = f.document_id
		WHERE f.project_id = $1 AND f.source = 'rule' AND f.status = 'open' AND d.deleted_at IS NULL
		ORDER BY CASE f.severity WHEN 'error' THEN 0 WHEN 'warn' THEN 1 ELSE 2 END, f.created_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	for fRows.Next() {
		var pf PlotFinding
		var docID uuid.UUID
		if err := fRows.Scan(&pf.ID, &docID, &pf.DocumentTitle, &pf.Category, &pf.Severity, &pf.BlockID, &pf.Title, &pf.Message); err != nil {
			fRows.Close()
			return nil, err
		}
		pf.DocumentID = docID.String()
		view.Findings = append(view.Findings, pf)
		if pf.Category == "branch" {
			findingCounts[docID]++
		}
	}
	fRows.Close()
	if err := fRows.Err(); err != nil {
		return nil, err
	}

	for i, sc := range in.Scenes {
		sr := sceneRows[i]
		node := PlotNode{
			ID: sc.ID.String(), Title: sc.Title, Path: sc.Path, Order: i + 1,
			IsStart: sc.ID == start, IsEnding: sc.Ending,
			Unreachable: sc.ID != start && !reachable[sc.ID],
			DeadEnd:     !sc.Ending && outgoing[sc.ID] == 0,
			Preview:     sr.preview, DialogueCount: sc.DialogueCount, OptionCount: outgoing[sc.ID],
			FindingCount: findingCounts[sc.ID],
		}
		if x, ok := entity.MetaFloat(sr.meta, "x"); ok {
			node.X = &x
		}
		if y, ok := entity.MetaFloat(sr.meta, "y"); ok {
			node.Y = &y
		}
		view.Nodes = append(view.Nodes, node)
		if sc.Ending {
			view.Stats.Endings++
		}
		if node.Unreachable {
			view.Stats.Unreachable++
		}
		if node.DeadEnd {
			view.Stats.DeadEnds++
		}
	}

	vRows, err := s.pool.Query(ctx, `SELECT id, name, attributes FROM entities
		WHERE project_id = $1 AND kind = 'variable' AND status IN ('pending','active') ORDER BY lower(name)`, projectID)
	if err != nil {
		return nil, err
	}
	defer vRows.Close()
	for vRows.Next() {
		var id uuid.UUID
		var name string
		var attrsRaw []byte
		if err := vRows.Scan(&id, &name, &attrsRaw); err != nil {
			return nil, err
		}
		attrs := map[string]any{}
		_ = json.Unmarshal(attrsRaw, &attrs)
		vt, _ := attrs["type"].(string)
		if vt == "" {
			vt = "int"
		}
		pv := PlotVariable{ID: id.String(), Name: name, Type: vt}
		pv.Default = attrText(attrs["default"])
		pv.Description = attrText(attrs["description"])
		view.Variables = append(view.Variables, pv)
	}
	if err := vRows.Err(); err != nil {
		return nil, err
	}

	view.Stats.Scenes = len(view.Nodes)
	view.Stats.Edges = len(view.Edges)
	view.Stats.Branches = len(view.Edges)
	view.Stats.Findings = len(view.Findings)
	return view, nil
}

func attrText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}
