// Package admin owns model profiles, purpose bindings and usage summaries.
package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/great-magician-01/bard/internal/ai"
	"github.com/great-magician-01/bard/internal/entity"
)

// Service implements administrator model-profile use cases.
type Service struct {
	pool   *pgxpool.Pool
	secret []byte
}

// New builds the admin service.
func New(pool *pgxpool.Pool, secret []byte) *Service {
	return &Service{pool: pool, secret: secret}
}

// ProfileInput creates a model profile; APIKey may be empty.
type ProfileInput struct {
	Name         string
	BaseURL      string
	APIKey       string
	Model        string
	Capabilities entity.Capabilities
	Enabled      bool
}

// ProfilePatch updates selected fields; nil leaves a field unchanged.
type ProfilePatch struct {
	Name         *string
	BaseURL      *string
	APIKey       *string
	Model        *string
	Capabilities *entity.Capabilities
	Enabled      *bool
}

// BindingInput is one purpose -> profile binding.
type BindingInput struct {
	Purpose   string
	ProfileID uuid.UUID
}

const profileColumns = `id, name, base_url, api_key_enc, model, capabilities, enabled, created_at, updated_at`

type rowScanner interface{ Scan(dest ...any) error }

func scanProfile(row rowScanner) (*entity.ModelProfile, error) {
	var p entity.ModelProfile
	var caps []byte
	err := row.Scan(&p.ID, &p.Name, &p.BaseURL, &p.APIKeyEnc, &p.Model, &caps, &p.Enabled, &p.CreatedAt, &p.UpdatedAt)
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
	return &p, nil
}

func isUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (s *Service) audit(ctx context.Context, actorID uuid.UUID, action, targetType, targetID string, detail any, ip string) {
	raw := []byte("{}")
	if b, err := json.Marshal(detail); err == nil {
		raw = b
	}
	var ipArg any
	if strings.TrimSpace(ip) != "" {
		ipArg = strings.TrimSpace(ip)
	}
	_, _ = s.pool.Exec(ctx, `INSERT INTO audit_logs (actor_id, action, target_type, target_id, detail, ip) VALUES ($1, $2, $3, $4, $5, $6)`,
		&actorID, action, targetType, targetID, raw, ipArg)
}

func validateProfile(name, baseURL, model string) (string, string, string, error) {
	name = strings.TrimSpace(name)
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	model = strings.TrimSpace(model)
	if name == "" || len([]rune(name)) > 64 {
		return "", "", "", entity.BadRequest("invalid_request", "档案名称不能为空且不超过 64 字")
	}
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", "", entity.BadRequest("invalid_request", "接口地址必须是 http/https URL")
	}
	if model == "" || len([]rune(model)) > 128 {
		return "", "", "", entity.BadRequest("invalid_request", "模型名不能为空且不超过 128 字")
	}
	return name, baseURL, model, nil
}

// ListProfiles returns all model profiles including encrypted key bytes.
func (s *Service) ListProfiles(ctx context.Context) ([]entity.ModelProfile, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+profileColumns+` FROM model_profiles ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entity.ModelProfile
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// ProfileByID loads one profile.
func (s *Service) ProfileByID(ctx context.Context, id uuid.UUID) (*entity.ModelProfile, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+profileColumns+` FROM model_profiles WHERE id = $1`, id)
	return scanProfile(row)
}

// CreateProfile stores a new model profile, encrypting the API key.
func (s *Service) CreateProfile(ctx context.Context, actorID uuid.UUID, input ProfileInput, ip string) (*entity.ModelProfile, error) {
	name, baseURL, model, err := validateProfile(input.Name, input.BaseURL, input.Model)
	if err != nil {
		return nil, err
	}
	var enc []byte
	if strings.TrimSpace(input.APIKey) != "" {
		enc, err = ai.EncryptSecret(s.secret, strings.TrimSpace(input.APIKey))
		if err != nil {
			return nil, err
		}
	}
	caps := input.Capabilities.Normalize()
	capsJSON, _ := json.Marshal(caps)
	row := s.pool.QueryRow(ctx, `INSERT INTO model_profiles (name, base_url, api_key_enc, model, capabilities, enabled)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+profileColumns,
		name, baseURL, enc, model, capsJSON, input.Enabled)
	p, err := scanProfile(row)
	if err != nil {
		if isUnique(err) {
			return nil, entity.Conflict("profile_exists", "模型档案名称已存在")
		}
		return nil, err
	}
	s.audit(ctx, actorID, "model_profile.create", "model_profile", p.ID.String(), map[string]any{"name": p.Name, "model": p.Model}, ip)
	return p, nil
}

// UpdateProfile patches an existing profile.
func (s *Service) UpdateProfile(ctx context.Context, actorID uuid.UUID, id uuid.UUID, patch ProfilePatch, ip string) (*entity.ModelProfile, error) {
	p, err := s.ProfileByID(ctx, id)
	if err != nil {
		return nil, err
	}
	name, baseURL, model := p.Name, p.BaseURL, p.Model
	if patch.Name != nil {
		name = *patch.Name
	}
	if patch.BaseURL != nil {
		baseURL = *patch.BaseURL
	}
	if patch.Model != nil {
		model = *patch.Model
	}
	name, baseURL, model, err = validateProfile(name, baseURL, model)
	if err != nil {
		return nil, err
	}
	if patch.APIKey != nil && strings.TrimSpace(*patch.APIKey) != "" {
		enc, err := ai.EncryptSecret(s.secret, strings.TrimSpace(*patch.APIKey))
		if err != nil {
			return nil, err
		}
		p.APIKeyEnc = enc
	}
	if patch.Capabilities != nil {
		p.Capabilities = patch.Capabilities.Normalize()
	} else {
		p.Capabilities = p.Capabilities.Normalize()
	}
	if patch.Enabled != nil {
		p.Enabled = *patch.Enabled
	}
	capsJSON, _ := json.Marshal(p.Capabilities)
	row := s.pool.QueryRow(ctx, `UPDATE model_profiles SET name = $2, base_url = $3, api_key_enc = $4, model = $5, capabilities = $6, enabled = $7, updated_at = now()
		WHERE id = $1 RETURNING `+profileColumns,
		id, name, baseURL, p.APIKeyEnc, model, capsJSON, p.Enabled)
	updated, err := scanProfile(row)
	if err != nil {
		if isUnique(err) {
			return nil, entity.Conflict("profile_exists", "模型档案名称已存在")
		}
		return nil, err
	}
	s.audit(ctx, actorID, "model_profile.update", "model_profile", id.String(), map[string]any{"name": updated.Name, "enabled": updated.Enabled}, ip)
	return updated, nil
}

// DeleteProfile removes a profile; bindings pointing at it are removed too.
func (s *Service) DeleteProfile(ctx context.Context, actorID uuid.UUID, id uuid.UUID, ip string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM model_profiles WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return entity.ErrNotFound
	}
	s.audit(ctx, actorID, "model_profile.delete", "model_profile", id.String(), map[string]any{}, ip)
	return nil
}

// ListBindings returns all purpose bindings.
func (s *Service) ListBindings(ctx context.Context) ([]entity.AIBinding, error) {
	rows, err := s.pool.Query(ctx, `SELECT purpose, profile_id, updated_at FROM ai_bindings ORDER BY purpose`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entity.AIBinding
	for rows.Next() {
		var b entity.AIBinding
		if err := rows.Scan(&b.Purpose, &b.ProfileID, &b.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ReplaceBindings replaces the full purpose -> profile map.
func (s *Service) ReplaceBindings(ctx context.Context, actorID uuid.UUID, inputs []BindingInput, ip string) error {
	valid := map[string]bool{}
	for _, p := range entity.Purposes {
		valid[p] = true
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, in := range inputs {
		if !valid[in.Purpose] {
			return entity.BadRequest("invalid_request", "未知的用途："+in.Purpose)
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM model_profiles WHERE id = $1)`, in.ProfileID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return entity.BadRequest("invalid_request", "绑定的模型档案不存在")
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM ai_bindings`); err != nil {
		return err
	}
	for _, in := range inputs {
		if _, err := tx.Exec(ctx, `INSERT INTO ai_bindings (purpose, profile_id, updated_at) VALUES ($1, $2, now())`, in.Purpose, in.ProfileID); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	detail := map[string]string{}
	for _, in := range inputs {
		detail[in.Purpose] = in.ProfileID.String()
	}
	s.audit(ctx, actorID, "ai_bindings.update", "ai_bindings", "", detail, ip)
	return nil
}

// UsageSummary aggregates usage between from (inclusive) and to (exclusive).
func (s *Service) UsageSummary(ctx context.Context, from, to string) (entity.UsageTotals, []entity.UsageBreakdown, []entity.UsageBreakdown, error) {
	var totals entity.UsageTotals
	var byProject, byPurpose []entity.UsageBreakdown
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(tokens_in),0), COALESCE(SUM(tokens_out),0), COALESCE(SUM(cost_estimate),0)::float8, COUNT(*)
		FROM usage_ledger WHERE created_at >= $1::timestamptz AND created_at < $2::timestamptz`, from, to).
		Scan(&totals.TokensIn, &totals.TokensOut, &totals.Cost, &totals.Calls)
	if err != nil {
		return totals, nil, nil, err
	}
	readBreakdown := func(query string) ([]entity.UsageBreakdown, error) {
		rows, err := s.pool.Query(ctx, query, from, to)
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
	byProject, err = readBreakdown(`SELECT COALESCE(p.name, '未归属项目'), SUM(u.tokens_in), SUM(u.tokens_out), COALESCE(SUM(u.cost_estimate),0)::float8, COUNT(*)
		FROM usage_ledger u LEFT JOIN projects p ON p.id = u.project_id
		WHERE u.created_at >= $1::timestamptz AND u.created_at < $2::timestamptz
		GROUP BY p.name ORDER BY SUM(u.tokens_in + u.tokens_out) DESC LIMIT 50`)
	if err != nil {
		return totals, nil, nil, err
	}
	byPurpose, err = readBreakdown(`SELECT purpose, SUM(tokens_in), SUM(tokens_out), COALESCE(SUM(cost_estimate),0)::float8, COUNT(*)
		FROM usage_ledger WHERE created_at >= $1::timestamptz AND created_at < $2::timestamptz
		GROUP BY purpose ORDER BY SUM(tokens_in + tokens_out) DESC`)
	if err != nil {
		return totals, nil, nil, err
	}
	return totals, byProject, byPurpose, nil
}
