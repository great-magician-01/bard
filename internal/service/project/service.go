// Package project owns project CRUD and card statistics.
package project

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/great-magician-01/bard/internal/entity"
)

// Service implements project use cases.
type Service struct {
	pool *pgxpool.Pool
	loc  *time.Location
}

// New builds the project service.
func New(pool *pgxpool.Pool, loc *time.Location) *Service {
	return &Service{pool: pool, loc: loc}
}

type rowScanner interface{ Scan(dest ...any) error }

const projectColumns = `p.id, p.owner_id, p.name, p.kind, p.settings, p.deleted_at, p.created_at, p.updated_at`

const projectColumnsPlain = `id, owner_id, name, kind, settings, deleted_at, created_at, updated_at`

func scanProject(row rowScanner) (*entity.Project, error) {
	var p entity.Project
	var settings []byte
	err := row.Scan(&p.ID, &p.OwnerID, &p.Name, &p.Kind, &settings, &p.DeletedAt, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Settings = entity.ParseSettings(settings)
	return &p, nil
}

func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 80 {
		return "", entity.BadRequest("invalid_request", "项目名称不能为空且不超过 80 字")
	}
	return name, nil
}

// Create inserts a new project.
func (s *Service) Create(ctx context.Context, ownerID uuid.UUID, name, kind string) (*entity.Project, error) {
	name, err := validName(name)
	if err != nil {
		return nil, err
	}
	if _, ok := entity.SpecFor(kind); !ok {
		return nil, entity.BadRequest("invalid_request", "项目类型必须是 novel 或 game")
	}
	settings := entity.DefaultSettings()
	raw, _ := jsonMarshal(settings)
	row := s.pool.QueryRow(ctx, `INSERT INTO projects (owner_id, name, kind, settings)
		VALUES ($1, $2, $3, $4) RETURNING `+projectColumnsPlain, ownerID, name, kind, raw)
	return scanProject(row)
}

// statsQuery selects card statistics; $1 owner, $2 day.
const listQuery = `SELECT ` + projectColumns + `,
	(SELECT count(*) FROM documents d WHERE d.project_id = p.id AND d.deleted_at IS NULL
		AND d.kind = CASE WHEN p.kind = 'game' THEN 'scene' ELSE 'chapter' END) AS units,
	(SELECT COALESCE(SUM(word_count), 0) FROM documents d WHERE d.project_id = p.id AND d.deleted_at IS NULL
		AND d.kind IN ('chapter','scene')) AS words,
	(SELECT count(*) FROM ai_findings f JOIN documents d ON d.id = f.document_id
		WHERE f.project_id = p.id AND f.status = 'open' AND d.deleted_at IS NULL) AS open_findings,
	(SELECT count(*) FROM ai_findings f JOIN documents d ON d.id = f.document_id
		WHERE f.project_id = p.id AND f.status = 'open' AND f.source = 'rule' AND d.deleted_at IS NULL) AS rule_findings,
	COALESCE((SELECT pd.words FROM project_daily pd WHERE pd.project_id = p.id AND pd.day = $2::date), 0) AS today_words,
	(SELECT count(*) FROM documents d WHERE d.project_id = p.id AND d.deleted_at IS NULL AND d.kind = 'scene'
		AND COALESCE((d.meta->>'ending')::boolean, false)) AS endings
	FROM projects p WHERE p.owner_id = $1 AND p.deleted_at IS NULL ORDER BY p.updated_at DESC`

func (s *Service) today() string { return time.Now().In(s.loc).Format("2006-01-02") }

func scanListItem(row rowScanner) (*entity.ProjectListItem, error) {
	var item entity.ProjectListItem
	var settings []byte
	err := row.Scan(&item.ID, &item.OwnerID, &item.Name, &item.Kind, &settings, &item.DeletedAt, &item.CreatedAt, &item.UpdatedAt,
		&item.Stats.Units, &item.Stats.WordCount, &item.Stats.OpenFindings, &item.Stats.RuleFindings, &item.Stats.TodayWords, &item.Stats.Endings)
	if err != nil {
		return nil, err
	}
	item.Settings = entity.ParseSettings(settings)
	item.Stats.DailyGoal = item.Settings.DailyGoal
	return &item, nil
}

// List returns owned projects with card statistics.
func (s *Service) List(ctx context.Context, ownerID uuid.UUID) ([]entity.ProjectListItem, error) {
	rows, err := s.pool.Query(ctx, listQuery, ownerID, s.today())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []entity.ProjectListItem{}
	for rows.Next() {
		item, err := scanListItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

// Get loads one owned project.
func (s *Service) Get(ctx context.Context, ownerID, id uuid.UUID) (*entity.Project, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+projectColumns+` FROM projects p WHERE p.id = $1 AND p.owner_id = $2 AND p.deleted_at IS NULL`, id, ownerID)
	return scanProject(row)
}

// GetWithStats loads one owned project with card statistics.
func (s *Service) GetWithStats(ctx context.Context, ownerID, id uuid.UUID) (*entity.ProjectListItem, error) {
	query := strings.Replace(listQuery,
		"WHERE p.owner_id = $1 AND p.deleted_at IS NULL ORDER BY p.updated_at DESC",
		"WHERE p.owner_id = $1 AND p.deleted_at IS NULL AND p.id = $3", 1)
	row := s.pool.QueryRow(ctx, query, ownerID, s.today(), id)
	item, err := scanListItem(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	return item, err
}

// SettingsPatch is a partial settings update; nil fields stay unchanged.
type SettingsPatch struct {
	DailyGoal           *int
	ArtStyleAnchor      *string
	AIMonthlyTokenLimit *int
	CountPunctuation    *bool
	ReviewProse         *bool
}

// Update patches a project's name and/or settings.
func (s *Service) Update(ctx context.Context, ownerID, id uuid.UUID, name *string, patch *SettingsPatch) (*entity.Project, error) {
	p, err := s.Get(ctx, ownerID, id)
	if err != nil {
		return nil, err
	}
	if name != nil {
		n, err := validName(*name)
		if err != nil {
			return nil, err
		}
		p.Name = n
	}
	if patch != nil {
		if patch.DailyGoal != nil {
			if *patch.DailyGoal < 100 || *patch.DailyGoal > 100000 {
				return nil, entity.BadRequest("invalid_request", "每日目标需在 100–100000 之间")
			}
			p.Settings.DailyGoal = *patch.DailyGoal
		}
		if patch.ArtStyleAnchor != nil {
			anchor := strings.TrimSpace(*patch.ArtStyleAnchor)
			if len([]rune(anchor)) > 1000 {
				return nil, entity.BadRequest("invalid_request", "画风锚点不超过 1000 字")
			}
			p.Settings.ArtStyleAnchor = anchor
		}
		if patch.AIMonthlyTokenLimit != nil {
			if *patch.AIMonthlyTokenLimit < 0 {
				return nil, entity.BadRequest("invalid_request", "月度 token 上限不能为负数")
			}
			p.Settings.AIMonthlyTokenLimit = *patch.AIMonthlyTokenLimit
		}
		if patch.CountPunctuation != nil {
			p.Settings.CountPunctuation = *patch.CountPunctuation
		}
		if patch.ReviewProse != nil {
			p.Settings.ReviewProse = *patch.ReviewProse
		}
	}
	p.Settings = p.Settings.Normalize()
	raw, _ := jsonMarshal(p.Settings)
	row := s.pool.QueryRow(ctx, `UPDATE projects SET name = $3, settings = $4, updated_at = now()
		WHERE id = $1 AND owner_id = $2 AND deleted_at IS NULL RETURNING `+projectColumnsPlain, id, ownerID, p.Name, raw)
	return scanProject(row)
}

// UpdateSettings replaces the settings blob for internal callers.
func (s *Service) UpdateSettings(ctx context.Context, id uuid.UUID, settings entity.ProjectSettings) error {
	raw, _ := jsonMarshal(settings)
	_, err := s.pool.Exec(ctx, `UPDATE projects SET settings = $2, updated_at = now() WHERE id = $1`, id, raw)
	return err
}

// Delete soft-deletes an owned project.
func (s *Service) Delete(ctx context.Context, ownerID, id uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('bard-document-tree'), hashtext($1::text))`, id); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE projects SET deleted_at = now(), updated_at = now()
		WHERE id = $1 AND owner_id = $2 AND deleted_at IS NULL`, id, ownerID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return entity.ErrNotFound
	}
	return tx.Commit(ctx)
}

// Kind returns the project kind for an owned project.
func (s *Service) Kind(ctx context.Context, ownerID, id uuid.UUID) (string, error) {
	var kind string
	err := s.pool.QueryRow(ctx, `SELECT kind FROM projects WHERE id = $1 AND owner_id = $2 AND deleted_at IS NULL`, id, ownerID).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", entity.ErrNotFound
	}
	return kind, err
}

// Touch bumps a project's updated_at.
func (s *Service) Touch(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE projects SET updated_at = now() WHERE id = $1`, id)
	return err
}

func jsonMarshal(v any) ([]byte, error) {
	return json.Marshal(v)
}
