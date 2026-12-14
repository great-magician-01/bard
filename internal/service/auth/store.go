package auth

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

	"github.com/great-magician-01/bard/internal/entity"
)

// Store implements UserStore with handwritten pgx SQL.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore builds a Store on the shared connection pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

const userColumns = `id, username, display_name, password_hash, role, status, must_change_password, approved_by, approved_at, last_login_at, created_at, updated_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanUser(row rowScanner) (*entity.User, error) {
	var u entity.User
	err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.PasswordHash, &u.Role, &u.Status,
		&u.MustChangePassword, &u.ApprovedBy, &u.ApprovedAt, &u.LastLoginAt, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (s *Store) CreateUser(ctx context.Context, username, displayName, passwordHash, role, status string, mustChange bool) (*entity.User, error) {
	row := s.pool.QueryRow(ctx, `INSERT INTO users (username, display_name, password_hash, role, status, must_change_password)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING `+userColumns, username, displayName, passwordHash, role, status, mustChange)
	u, err := scanUser(row)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, entity.ErrConflict
		}
		return nil, err
	}
	return u, nil
}

func (s *Store) UserByUsername(ctx context.Context, username string) (*entity.User, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE lower(username) = lower($1)`, username)
	return scanUser(row)
}

func (s *Store) UserByID(ctx context.Context, id uuid.UUID) (*entity.User, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE id = $1`, id)
	return scanUser(row)
}

func (s *Store) CreateSession(ctx context.Context, userID uuid.UUID, tokenHash, ip, userAgent string, expiresAt time.Time) error {
	var ipArg any
	if strings.TrimSpace(ip) != "" {
		ipArg = strings.TrimSpace(ip)
	}
	if len(userAgent) > 512 {
		userAgent = userAgent[:512]
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, ip, user_agent, expires_at) VALUES ($1, $2, $3, $4, $5)`,
		tokenHash, userID, ipArg, userAgent, expiresAt)
	return err
}

func (s *Store) UserBySession(ctx context.Context, tokenHash string, now time.Time) (*entity.User, time.Time, error) {
	var u entity.User
	var expires time.Time
	err := s.pool.QueryRow(ctx, `SELECT u.id, u.username, u.display_name, u.password_hash, u.role, u.status, u.must_change_password,
		u.approved_by, u.approved_at, u.last_login_at, u.created_at, u.updated_at, s.expires_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > $2 AND u.status = 'active'`,
		tokenHash, now).Scan(&u.ID, &u.Username, &u.DisplayName, &u.PasswordHash, &u.Role, &u.Status,
		&u.MustChangePassword, &u.ApprovedBy, &u.ApprovedAt, &u.LastLoginAt, &u.CreatedAt, &u.UpdatedAt, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, time.Time{}, entity.ErrNotFound
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	return &u, expires, nil
}

func (s *Store) ExtendSession(ctx context.Context, tokenHash string, newExpiry time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE sessions SET expires_at = $2 WHERE token_hash = $1 AND revoked_at IS NULL`, tokenHash, newExpiry)
	return err
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash)
	return err
}

func (s *Store) DeleteOtherSessions(ctx context.Context, userID uuid.UUID, keepTokenHash string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2`, userID, keepTokenHash)
	return err
}

func (s *Store) UpdatePassword(ctx context.Context, userID uuid.UUID, passwordHash string, mustChange bool) error {
	_, err := s.pool.Exec(ctx, `UPDATE users SET password_hash = $2, must_change_password = $3, updated_at = now() WHERE id = $1`, userID, passwordHash, mustChange)
	return err
}

func (s *Store) TouchLastLogin(ctx context.Context, userID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE users SET last_login_at = now() WHERE id = $1`, userID)
	return err
}

func (s *Store) AdminExists(ctx context.Context) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE role = 'admin')`).Scan(&exists)
	return exists, err
}

const bootstrapLockID int64 = 0x6261726461646d69 // "bardadmi"

func (s *Store) CreateInitialAdmin(ctx context.Context, username, displayName, passwordHash string) (*entity.User, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, bootstrapLockID); err != nil {
		return nil, false, err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE role = 'admin')`).Scan(&exists); err != nil {
		return nil, false, err
	}
	if exists {
		return nil, false, tx.Commit(ctx)
	}
	row := tx.QueryRow(ctx, `INSERT INTO users (username, display_name, password_hash, role, status, must_change_password)
		VALUES ($1, $2, $3, 'admin', 'active', true)
		RETURNING `+userColumns, username, displayName, passwordHash)
	u, err := scanUser(row)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, false, err
	}
	return u, true, nil
}

func (s *Store) ListUsers(ctx context.Context, status string) ([]entity.User, error) {
	query := `SELECT ` + userColumns + ` FROM users`
	var args []any
	if status != "" {
		query += ` WHERE status = $1`
		args = append(args, status)
	}
	query += ` ORDER BY created_at DESC, username ASC`
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entity.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

func (s *Store) ApproveUser(ctx context.Context, id, actorID uuid.UUID) (*entity.User, error) {
	row := s.pool.QueryRow(ctx, `UPDATE users SET status = 'active', approved_by = $2, approved_at = now(), updated_at = now()
		WHERE id = $1 RETURNING `+userColumns, id, actorID)
	return scanUser(row)
}

func (s *Store) SetUserStatus(ctx context.Context, id uuid.UUID, status string, revokeSessions bool) (*entity.User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	row := tx.QueryRow(ctx, `UPDATE users SET status = $2, updated_at = now() WHERE id = $1 RETURNING `+userColumns, id, status)
	u, err := scanUser(row)
	if err != nil {
		return nil, err
	}
	if revokeSessions {
		if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, id); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return u, nil
}

func (s *Store) ResetPassword(ctx context.Context, id uuid.UUID, passwordHash string) (*entity.User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	row := tx.QueryRow(ctx, `UPDATE users SET password_hash = $2, must_change_password = true, updated_at = now()
		WHERE id = $1 RETURNING `+userColumns, id, passwordHash)
	u, err := scanUser(row)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return u, nil
}

func (s *Store) WriteAudit(ctx context.Context, actorID *uuid.UUID, action, targetType, targetID string, detail any, ip string) error {
	raw := []byte("{}")
	if detail != nil {
		if b, err := json.Marshal(detail); err == nil {
			raw = b
		}
	}
	var ipArg any
	if strings.TrimSpace(ip) != "" {
		ipArg = strings.TrimSpace(ip)
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO audit_logs (actor_id, action, target_type, target_id, detail, ip) VALUES ($1, $2, $3, $4, $5, $6)`,
		actorID, action, targetType, targetID, raw, ipArg)
	return err
}

func (s *Store) ListAuditLogs(ctx context.Context, limit, offset int) ([]entity.AuditLog, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id, a.actor_id, COALESCE(u.username, ''), a.action, a.target_type, a.target_id, a.detail,
			COALESCE(host(a.ip), ''), a.created_at
		FROM audit_logs a LEFT JOIN users u ON u.id = a.actor_id
		ORDER BY a.created_at DESC, a.id DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entity.AuditLog
	for rows.Next() {
		var a entity.AuditLog
		var detail []byte
		if err := rows.Scan(&a.ID, &a.ActorID, &a.ActorName, &a.Action, &a.TargetType, &a.TargetID, &detail, &a.IP, &a.CreatedAt); err != nil {
			return nil, err
		}
		a.Detail = map[string]any{}
		_ = json.Unmarshal(detail, &a.Detail)
		out = append(out, a)
	}
	return out, rows.Err()
}
