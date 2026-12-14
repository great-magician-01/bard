package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/events"
	"github.com/great-magician-01/bard/internal/jobs"
	"github.com/great-magician-01/bard/internal/logger"
	reviewservice "github.com/great-magician-01/bard/internal/service/review"
)

// Service orchestrates AI features: structured background jobs, streaming
// inline assistance, suggestions, asset prompts and usage metering.
type Service struct {
	pool     *pgxpool.Pool
	queue    *jobs.Queue
	bus      *events.Bus
	review   *reviewservice.Service
	provider Provider
	secret   []byte
	timeout  time.Duration
	log      *logger.Logger
	store    *store

	// semMu guards sems: one cancelable concurrency limiter per profile.
	semMu sync.Mutex
	sems  map[string]*semaphore

	// hookMu guards entitiesHook, which the composition root installs so
	// extraction results can refresh derived project data without this package
	// importing the plot service.
	hookMu       sync.RWMutex
	entitiesHook func(projectID uuid.UUID)
}

// New builds the AI service.
func New(pool *pgxpool.Pool, queue *jobs.Queue, bus *events.Bus, review *reviewservice.Service,
	provider Provider, secret []byte, timeout time.Duration, log *logger.Logger) *Service {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	if provider == nil {
		provider = NewOpenAIClient()
	}
	return &Service{
		pool: pool, queue: queue, bus: bus, review: review, provider: provider,
		secret: secret, timeout: timeout, log: log, store: &store{pool: pool},
	}
}

// SetEntitiesChangedHook installs a callback invoked after every
// entities.changed event this service publishes.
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

func (s *Service) chatContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, s.timeout)
}

func (s *Service) loadProfile(ctx context.Context, id uuid.UUID) (*entity.ModelProfile, error) {
	var p entity.ModelProfile
	var caps []byte
	err := s.pool.QueryRow(ctx, `SELECT id, name, base_url, api_key_enc, model, capabilities, enabled
		FROM model_profiles WHERE id = $1`, id).
		Scan(&p.ID, &p.Name, &p.BaseURL, &p.APIKeyEnc, &p.Model, &caps, &p.Enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Capabilities = entity.Capabilities{}
	if len(caps) > 0 {
		_ = json.Unmarshal(caps, &p.Capabilities)
	}
	p.Capabilities = p.Capabilities.Normalize()
	return &p, nil
}

func (s *Service) resolveProfile(ctx context.Context, purpose string) (*entity.ModelProfile, string, error) {
	var profileID uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT b.profile_id FROM ai_bindings b
		JOIN model_profiles p ON p.id = b.profile_id WHERE b.purpose = $1 AND p.enabled = true`, purpose).Scan(&profileID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = s.pool.QueryRow(ctx, `SELECT id FROM model_profiles WHERE enabled = true ORDER BY created_at ASC LIMIT 1`).Scan(&profileID)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", entity.BadRequest("ai_not_configured", "尚未配置可用的模型档案，请管理员在后台添加")
	}
	if err != nil {
		return nil, "", err
	}
	profile, err := s.loadProfile(ctx, profileID)
	if err != nil {
		return nil, "", err
	}
	if !profile.Enabled {
		return nil, "", entity.BadRequest("ai_not_configured", "模型档案已停用")
	}
	key, err := DecryptSecret(s.secret, profile.APIKeyEnc)
	if err != nil {
		return nil, "", err
	}
	return profile, key, nil
}

func monthBounds(now time.Time) (time.Time, time.Time) {
	loc := time.Local
	now = now.In(loc)
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	return start, start.AddDate(0, 1, 0)
}

func (s *Service) checkQuota(ctx context.Context, projectID uuid.UUID, settings entity.ProjectSettings) error {
	if settings.AIMonthlyTokenLimit <= 0 {
		return nil
	}
	start, end := monthBounds(time.Now())
	var used int64
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(tokens_in + tokens_out), 0) FROM usage_ledger
		WHERE project_id = $1 AND created_at >= $2 AND created_at < $3`, projectID, start, end).Scan(&used)
	if err != nil {
		return err
	}
	if used >= int64(settings.AIMonthlyTokenLimit) {
		return entity.NewAPIError(http.StatusTooManyRequests, "quota_exceeded", "本月 AI 用量已达上限，请在项目设置中调整或等待下月重置")
	}
	return nil
}

// recordUsage appends one row for every execution. A released or retried job
// calls the provider again, so each execution must be included in the quota.
func (s *Service) recordUsage(ctx context.Context, userID, projectID *uuid.UUID, purpose string, profile *entity.ModelProfile, usage Usage, jobID *uuid.UUID) {
	if profile == nil {
		return
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO usage_ledger
		(user_id, project_id, purpose, model_profile_id, model, tokens_in, tokens_out, cost_estimate, job_id, estimated)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 0, $8, $9)`,
		userID, projectID, purpose, profile.ID, profile.Model, usage.TokensIn, usage.TokensOut, jobID, usage.Estimated)
	if err != nil && s.log != nil {
		s.log.Error("record usage failed", "error", err)
	}
}

// RunJob dispatches one background job.
func (s *Service) RunJob(ctx context.Context, job entity.AIJob) (any, int, int, *uuid.UUID, string, error) {
	switch job.Kind {
	case entity.JobExtract:
		return s.runExtract(ctx, job)
	case entity.JobSummarize:
		return s.runSummarize(ctx, job)
	case entity.JobRollup:
		return s.runRollup(ctx, job)
	case entity.JobReview:
		return s.runReview(ctx, job)
	case entity.JobArt:
		return s.runArtPrompts(ctx, job)
	default:
		return nil, 0, 0, nil, "", fmt.Errorf("unknown job kind %q", job.Kind)
	}
}

// EnqueueReview queues the model review groups for one chapter or scene.
func (s *Service) EnqueueReview(ctx context.Context, ownerID, docID uuid.UUID, groups []string, userID uuid.UUID) ([]*entity.AIJob, error) {
	if s.queue == nil {
		return nil, entity.BadRequest("ai_unavailable", "任务队列未启用")
	}
	doc, err := s.store.ownedDocForAI(ctx, ownerID, docID)
	if err != nil {
		return nil, err
	}
	if doc.Kind != entity.DocChapter && doc.Kind != entity.DocScene {
		return nil, entity.BadRequest("invalid_request", "只有章节和场景可以发起审稿")
	}
	if len(groups) == 0 {
		groups = []string{"consistency", "character"}
		if doc.Settings.ReviewProse {
			groups = append(groups, "prose")
		}
	}
	valid := map[string]bool{"consistency": true, "character": true, "prose": true}
	seen := map[string]bool{}
	var out []*entity.AIJob
	now := time.Now()
	for _, g := range groups {
		if !valid[g] {
			return nil, entity.BadRequest("invalid_request", "未知的审稿分组："+g)
		}
		if seen[g] {
			continue
		}
		seen[g] = true
		job, err := s.queue.Enqueue(ctx, jobs.EnqueueParams{
			ProjectID:   &doc.ProjectID,
			DocumentID:  &doc.ID,
			Kind:        entity.JobReview,
			DedupeKey:   fmt.Sprintf("review:%s:%s", doc.ID, g),
			Payload:     map[string]any{"document_id": doc.ID.String(), "group": g},
			RequestedBy: &userID,
			RunAfter:    &now,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, job)
	}
	return out, nil
}

// EnqueueArtPrompts queues batch generation of art prompts.
func (s *Service) EnqueueArtPrompts(ctx context.Context, ownerID, projectID uuid.UUID, entityIDs []uuid.UUID, assetType string, userID uuid.UUID) (*entity.AIJob, error) {
	if s.queue == nil {
		return nil, entity.BadRequest("ai_unavailable", "任务队列未启用")
	}
	var projectKind string
	err := s.pool.QueryRow(ctx, `SELECT kind FROM projects WHERE id = $1 AND owner_id = $2 AND deleted_at IS NULL`, projectID, ownerID).Scan(&projectKind)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	spec, _ := entity.SpecFor(projectKind)
	validType := false
	for _, at := range spec.AssetTypes {
		if at.Type == assetType {
			validType = true
			break
		}
	}
	if !validType {
		return nil, entity.BadRequest("invalid_request", "无效的资产类型")
	}
	seen := map[uuid.UUID]bool{}
	var ids []uuid.UUID
	for _, id := range entityIDs {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || len(ids) > 20 {
		return nil, entity.BadRequest("invalid_request", "请选择 1–20 个实体")
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM entities WHERE project_id = $1 AND id = ANY($2) AND status IN ('pending','active')`, projectID, ids).Scan(&count); err != nil {
		return nil, err
	}
	if count != len(ids) {
		return nil, entity.BadRequest("invalid_request", "选择的实体不存在或已归档")
	}
	idStrings := make([]string, 0, len(ids))
	for _, id := range ids {
		idStrings = append(idStrings, id.String())
	}
	sort.Strings(idStrings)
	keyHash := sha256.Sum256([]byte(strings.Join(idStrings, ",")))
	now := time.Now()
	return s.queue.Enqueue(ctx, jobs.EnqueueParams{
		ProjectID:   &projectID,
		Kind:        entity.JobArt,
		DedupeKey:   "art:" + projectID.String() + ":" + assetType + ":" + hex.EncodeToString(keyHash[:6]),
		Payload:     map[string]any{"entity_ids": idStrings, "asset_type": assetType},
		RequestedBy: &userID,
		RunAfter:    &now,
	})
}

// CancelJob cancels one queued job owned by ownerID. Canceling a queued
// extraction also clears the document's queued analysis state and publishes
// analysis.cancelled so clients stop waiting for results that will never come.
func (s *Service) CancelJob(ctx context.Context, ownerID, jobID uuid.UUID) (*entity.AIJob, error) {
	if s.queue == nil {
		return nil, entity.BadRequest("ai_unavailable", "任务队列未启用")
	}
	var kind string
	var projectID, documentID *uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT j.kind, j.project_id, j.document_id FROM ai_jobs j
		JOIN projects p ON p.id = j.project_id
		WHERE j.id = $1 AND p.owner_id = $2 AND p.deleted_at IS NULL`, jobID, ownerID).
		Scan(&kind, &projectID, &documentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	job, err := s.queue.Cancel(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if kind != entity.JobExtract || documentID == nil || projectID == nil {
		return job, nil
	}
	rev := 0
	err = s.pool.QueryRow(ctx, `UPDATE documents SET analysis_state = 'idle'
		WHERE id = $1 AND deleted_at IS NULL AND analysis_state = 'queued'
		RETURNING current_rev`, *documentID).Scan(&rev)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		if s.log != nil {
			s.log.Warn("clear analysis state after cancel failed", "error", err, "document_id", documentID.String())
		}
	}
	s.publish(*projectID, events.Event{
		Type: "analysis.cancelled", DocumentID: documentID.String(), Rev: rev,
		JobID: job.ID.String(), Status: entity.JobCanceled,
	})
	return job, nil
}

// ---- suggestions ----

const suggestionColumns = `s.id, s.project_id, s.document_id, s.base_rev, s.kind, s.selection, s.original, s.generated,
	s.status, s.model_profile_id, s.prompt_version, s.created_by, s.created_at, s.updated_at`

func scanSuggestion(row rowScanner) (*entity.AISuggestion, error) {
	var sg entity.AISuggestion
	var selection []byte
	err := row.Scan(&sg.ID, &sg.ProjectID, &sg.DocumentID, &sg.BaseRev, &sg.Kind, &selection, &sg.Original, &sg.Generated,
		&sg.Status, &sg.ModelProfileID, &sg.PromptVersion, &sg.CreatedBy, &sg.CreatedAt, &sg.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sg.Selection = json.RawMessage(selection)
	if len(sg.Selection) == 0 {
		sg.Selection = json.RawMessage("{}")
	}
	return &sg, nil
}

// ListSuggestions returns recent inline suggestions of an owned document.
func (s *Service) ListSuggestions(ctx context.Context, ownerID, docID uuid.UUID) ([]entity.AISuggestion, error) {
	var owned bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM documents d JOIN projects p ON p.id = d.project_id
		WHERE d.id = $1 AND p.owner_id = $2 AND p.deleted_at IS NULL)`, docID, ownerID).Scan(&owned); err != nil {
		return nil, err
	}
	if !owned {
		return nil, entity.ErrNotFound
	}
	rows, err := s.pool.Query(ctx, `SELECT `+suggestionColumns+` FROM ai_suggestions s
		WHERE s.document_id = $1 ORDER BY s.created_at DESC LIMIT 20`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []entity.AISuggestion{}
	for rows.Next() {
		sg, err := scanSuggestion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sg)
	}
	return out, rows.Err()
}

// UpdateSuggestionStatus marks a suggestion accepted or rejected.
func (s *Service) UpdateSuggestionStatus(ctx context.Context, ownerID, id uuid.UUID, status string) (*entity.AISuggestion, error) {
	if status != "accepted" && status != "rejected" {
		return nil, entity.BadRequest("invalid_request", "建议状态只能是 accepted 或 rejected")
	}
	row := s.pool.QueryRow(ctx, `UPDATE ai_suggestions s SET status = $2, updated_at = now()
		FROM documents d JOIN projects p ON p.id = d.project_id
		WHERE s.id = $1 AND s.document_id = d.id AND p.owner_id = $3
		RETURNING `+suggestionColumns, id, status, ownerID)
	return scanSuggestion(row)
}

// ---- asset prompts ----

const assetColumns = `a.id, a.project_id, a.entity_id, COALESCE(e.name, ''), a.asset_type, a.title, a.prompt_zh, a.prompt_en,
	a.negative_prompt, a.params, a.status, a.result_path, a.created_at, a.updated_at`

func scanAssetPrompt(row rowScanner) (*entity.AssetPrompt, error) {
	var p entity.AssetPrompt
	var params []byte
	err := row.Scan(&p.ID, &p.ProjectID, &p.EntityID, &p.EntityName, &p.AssetType, &p.Title, &p.PromptZH, &p.PromptEN,
		&p.NegativePrompt, &params, &p.Status, &p.ResultPath, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Params = map[string]any{}
	if len(params) > 0 {
		_ = json.Unmarshal(params, &p.Params)
	}
	return &p, nil
}

// ListAssetPrompts returns prompts of an owned project filtered by type/status.
func (s *Service) ListAssetPrompts(ctx context.Context, ownerID, projectID uuid.UUID, assetType, status string) ([]entity.AssetPrompt, error) {
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM projects WHERE id = $1 AND owner_id = $2 AND deleted_at IS NULL)`, projectID, ownerID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, entity.ErrNotFound
	}
	query := `SELECT ` + assetColumns + ` FROM asset_prompts a LEFT JOIN entities e ON e.id = a.entity_id WHERE a.project_id = $1`
	args := []any{projectID}
	if assetType != "" {
		args = append(args, assetType)
		query += fmt.Sprintf(" AND a.asset_type = $%d", len(args))
	}
	if status != "" {
		args = append(args, status)
		query += fmt.Sprintf(" AND a.status = $%d", len(args))
	}
	query += ` ORDER BY a.updated_at DESC`
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []entity.AssetPrompt{}
	for rows.Next() {
		p, err := scanAssetPrompt(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// AssetPromptPatch updates prompt status and reference image path.
type AssetPromptPatch struct {
	Status     *string
	ResultPath *string
}

// UpdateAssetPrompt patches one prompt.
func (s *Service) UpdateAssetPrompt(ctx context.Context, ownerID, id uuid.UUID, patch AssetPromptPatch) (*entity.AssetPrompt, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+assetColumns+` FROM asset_prompts a LEFT JOIN entities e ON e.id = a.entity_id
		JOIN projects p ON p.id = a.project_id WHERE a.id = $1 AND p.owner_id = $2 AND p.deleted_at IS NULL`, id, ownerID)
	cur, err := scanAssetPrompt(row)
	if err != nil {
		return nil, err
	}
	status, resultPath := cur.Status, cur.ResultPath
	if patch.Status != nil {
		switch *patch.Status {
		case "draft", "ready", "generated", "archived":
			status = *patch.Status
		default:
			return nil, entity.BadRequest("invalid_request", "无效的提示词状态")
		}
	}
	if patch.ResultPath != nil {
		rp := strings.TrimSpace(*patch.ResultPath)
		if len(rp) > 500 {
			return nil, entity.BadRequest("invalid_request", "成品图路径过长")
		}
		resultPath = rp
	}
	if _, err := s.pool.Exec(ctx, `UPDATE asset_prompts SET status = $2, result_path = $3, updated_at = now() WHERE id = $1`, id, status, resultPath); err != nil {
		return nil, err
	}
	row = s.pool.QueryRow(ctx, `SELECT `+assetColumns+` FROM asset_prompts a LEFT JOIN entities e ON e.id = a.entity_id WHERE a.id = $1`, id)
	updated, err := scanAssetPrompt(row)
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// DeleteAssetPrompt removes a prompt from an owned project.
func (s *Service) DeleteAssetPrompt(ctx context.Context, ownerID, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM asset_prompts a USING projects p
		WHERE a.id = $1 AND p.id = a.project_id AND p.owner_id = $2 AND p.deleted_at IS NULL`, id, ownerID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return entity.ErrNotFound
	}
	return nil
}

// UsageReport is the per-project monthly usage payload.
type UsageReport struct {
	Month     string                  `json:"month"`
	Limit     int                     `json:"limit"`
	Used      int64                   `json:"used"`
	Totals    entity.UsageTotals      `json:"totals"`
	ByDay     []entity.UsageBreakdown `json:"by_day"`
	ByPurpose []entity.UsageBreakdown `json:"by_purpose"`
}

// ProjectUsage aggregates one project's usage for a month (YYYY-MM).
func (s *Service) ProjectUsage(ctx context.Context, ownerID, projectID uuid.UUID, month string) (*UsageReport, error) {
	var settingsRaw []byte
	err := s.pool.QueryRow(ctx, `SELECT settings FROM projects WHERE id = $1 AND owner_id = $2 AND deleted_at IS NULL`, projectID, ownerID).Scan(&settingsRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	settings := entity.ParseSettings(settingsRaw)
	now := time.Now().In(time.Local)
	start, end := monthBounds(now)
	if month != "" {
		parsed, perr := time.ParseInLocation("2006-01", month, time.Local)
		if perr != nil {
			return nil, entity.BadRequest("invalid_request", "月份格式应为 YYYY-MM")
		}
		start = parsed
		end = start.AddDate(0, 1, 0)
	}
	report := &UsageReport{Month: start.Format("2006-01"), Limit: settings.AIMonthlyTokenLimit, ByDay: []entity.UsageBreakdown{}, ByPurpose: []entity.UsageBreakdown{}}
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(tokens_in),0), COALESCE(SUM(tokens_out),0),
			COALESCE(SUM(cost_estimate),0)::float8, COUNT(*) FROM usage_ledger
		WHERE project_id = $1 AND created_at >= $2 AND created_at < $3`, projectID, start, end).
		Scan(&report.Totals.TokensIn, &report.Totals.TokensOut, &report.Totals.Cost, &report.Totals.Calls); err != nil {
		return nil, err
	}
	report.Used = report.Totals.TokensIn + report.Totals.TokensOut
	read := func(query string) ([]entity.UsageBreakdown, error) {
		rows, err := s.pool.Query(ctx, query, projectID, start, end)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []entity.UsageBreakdown
		for rows.Next() {
			var b entity.UsageBreakdown
			if err := rows.Scan(&b.Key, &b.TokensIn, &b.TokensOut, &b.Cost, &b.Calls); err != nil {
				return nil, err
			}
			out = append(out, b)
		}
		return out, rows.Err()
	}
	report.ByDay, err = read(`SELECT to_char(created_at, 'YYYY-MM-DD'), SUM(tokens_in), SUM(tokens_out),
		COALESCE(SUM(cost_estimate),0)::float8, COUNT(*) FROM usage_ledger
		WHERE project_id = $1 AND created_at >= $2 AND created_at < $3 GROUP BY 1 ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	if report.ByDay == nil {
		report.ByDay = []entity.UsageBreakdown{}
	}
	report.ByPurpose, err = read(`SELECT purpose, SUM(tokens_in), SUM(tokens_out),
		COALESCE(SUM(cost_estimate),0)::float8, COUNT(*) FROM usage_ledger
		WHERE project_id = $1 AND created_at >= $2 AND created_at < $3 GROUP BY purpose ORDER BY purpose`)
	if err != nil {
		return nil, err
	}
	if report.ByPurpose == nil {
		report.ByPurpose = []entity.UsageBreakdown{}
	}
	return report, nil
}
