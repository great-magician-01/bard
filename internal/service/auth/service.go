package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/great-magician-01/bard/internal/entity"
)

const (
	// InitialAdminUsername is the fixed login of the bootstrapped administrator.
	InitialAdminUsername = "admin"
	initialAdminName     = "管理员"
)

// Service owns registration, login, sessions and account administration.
type Service struct {
	users      UserStore
	sessionTTL time.Duration
}

// New wires authentication use cases to their persistence port.
func New(users UserStore, sessionTTL time.Duration) *Service {
	if sessionTTL <= 0 {
		sessionTTL = 168 * time.Hour
	}
	return &Service{users: users, sessionTTL: sessionTTL}
}

// SessionTTL returns the configured sliding session lifetime.
func (s *Service) SessionTTL() time.Duration { return s.sessionTTL }

// Register creates a pending account that must be approved by an administrator.
func (s *Service) Register(ctx context.Context, username, displayName, password string) (*entity.User, error) {
	username = strings.TrimSpace(username)
	name, ok := entity.ValidDisplayName(displayName)
	if !entity.ValidUsername(username) || !ok || !entity.ValidPassword(password) {
		return nil, entity.BadRequest("invalid_request", "用户名需为 3–32 位字母、数字、下划线或连字符，密码至少 10 位")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	user, err := s.users.CreateUser(ctx, username, name, hash, entity.RoleUser, entity.StatusPending, false)
	if errors.Is(err, entity.ErrConflict) {
		return nil, entity.Conflict("username_taken", "用户名已被使用")
	}
	return user, err
}

// Login verifies credentials and creates a session for an active account.
func (s *Service) Login(ctx context.Context, username, password, ip, userAgent string) (*entity.User, string, error) {
	normalized := entity.NormalizeUsername(username)
	invalid := entity.NewAPIError(401, "invalid_credentials", "账号或密码不正确")
	if normalized == "" || password == "" || len([]rune(password)) > 128 {
		burnPasswordTime(password)
		return nil, "", invalid
	}
	user, err := s.users.UserByUsername(ctx, normalized)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			burnPasswordTime(password)
			return nil, "", invalid
		}
		return nil, "", err
	}
	if !VerifyPassword(user.PasswordHash, password) {
		return nil, "", invalid
	}
	switch user.Status {
	case entity.StatusPending:
		return nil, "", entity.NewAPIError(403, "pending_approval", "账号待管理员审核，审核通过后才能登录")
	case entity.StatusDisabled:
		return nil, "", entity.NewAPIError(403, "account_disabled", "账号已被禁用，请联系管理员")
	case entity.StatusActive:
	default:
		return nil, "", invalid
	}
	token, err := NewToken()
	if err != nil {
		return nil, "", err
	}
	expires := time.Now().Add(s.sessionTTL)
	if err := s.users.CreateSession(ctx, user.ID, HashToken(token), ip, userAgent, expires); err != nil {
		return nil, "", err
	}
	_ = s.users.TouchLastLogin(ctx, user.ID)
	return user, token, nil
}

// Logout removes the session behind a raw token.
func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.users.DeleteSession(ctx, HashToken(token))
}

// Resolve maps a raw session token to its active user and slides expiration.
func (s *Service) Resolve(ctx context.Context, token string) (*entity.User, error) {
	if token == "" {
		return nil, entity.ErrNotFound
	}
	hash := HashToken(token)
	now := time.Now()
	user, expires, err := s.users.UserBySession(ctx, hash, now)
	if err != nil {
		return nil, err
	}
	if expires.Sub(now) < s.sessionTTL/2 {
		_ = s.users.ExtendSession(ctx, hash, now.Add(s.sessionTTL))
	}
	return user, nil
}

// ChangePassword verifies the current password and sets a new one.
func (s *Service) ChangePassword(ctx context.Context, userID uuid.UUID, token, current, next string) error {
	if !entity.ValidPassword(next) {
		return entity.BadRequest("invalid_request", "新密码至少 10 位")
	}
	if current == next {
		return entity.BadRequest("invalid_request", "新密码不能与当前密码相同")
	}
	user, err := s.users.UserByID(ctx, userID)
	if err != nil {
		return err
	}
	if !VerifyPassword(user.PasswordHash, current) {
		return entity.BadRequest("invalid_current_password", "当前密码不正确")
	}
	hash, err := HashPassword(next)
	if err != nil {
		return err
	}
	if err := s.users.UpdatePassword(ctx, userID, hash, false); err != nil {
		return err
	}
	if token != "" {
		return s.users.DeleteOtherSessions(ctx, userID, HashToken(token))
	}
	return nil
}

// AdminExists reports whether any administrator account exists.
func (s *Service) AdminExists(ctx context.Context) (bool, error) {
	return s.users.AdminExists(ctx)
}

// CreateInitialAdmin inserts the first administrator unless one already exists.
func (s *Service) CreateInitialAdmin(ctx context.Context, username, displayName, passwordHash string) (*entity.User, bool, error) {
	return s.users.CreateInitialAdmin(ctx, username, displayName, passwordHash)
}

// BootstrapAdmin returns the username/display name used for the first admin.
func BootstrapAdmin() (string, string) { return InitialAdminUsername, initialAdminName }

// ListUsers lists accounts optionally filtered by status.
func (s *Service) ListUsers(ctx context.Context, status string) ([]entity.User, error) {
	switch status {
	case "", entity.StatusPending, entity.StatusActive, entity.StatusDisabled:
	default:
		return nil, entity.BadRequest("invalid_request", "无效的状态筛选")
	}
	return s.users.ListUsers(ctx, status)
}

// ApproveUser activates a pending registration.
func (s *Service) ApproveUser(ctx context.Context, actorID, targetID uuid.UUID, ip string) (*entity.User, error) {
	target, err := s.users.UserByID(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if target.Status != entity.StatusPending {
		return nil, entity.BadRequest("invalid_state", "只有待审核账号可以通过")
	}
	user, err := s.users.ApproveUser(ctx, targetID, actorID)
	if err != nil {
		return nil, err
	}
	_ = s.users.WriteAudit(ctx, &actorID, "user.approve", "user", targetID.String(), map[string]any{"username": target.Username}, ip)
	return user, nil
}

// DisableUser disables an account and revokes its sessions.
func (s *Service) DisableUser(ctx context.Context, actorID, targetID uuid.UUID, ip string) (*entity.User, error) {
	if actorID == targetID {
		return nil, entity.BadRequest("invalid_request", "不能禁用当前登录账号")
	}
	target, err := s.users.UserByID(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if target.Role == entity.RoleAdmin {
		return nil, entity.Forbidden("不能禁用管理员账号")
	}
	if target.Status == entity.StatusDisabled {
		return nil, entity.BadRequest("invalid_state", "账号已是禁用状态")
	}
	user, err := s.users.SetUserStatus(ctx, targetID, entity.StatusDisabled, true)
	if err != nil {
		return nil, err
	}
	_ = s.users.WriteAudit(ctx, &actorID, "user.disable", "user", targetID.String(), map[string]any{"username": target.Username}, ip)
	return user, nil
}

// EnableUser re-activates a disabled account.
func (s *Service) EnableUser(ctx context.Context, actorID, targetID uuid.UUID, ip string) (*entity.User, error) {
	target, err := s.users.UserByID(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if target.Status != entity.StatusDisabled {
		return nil, entity.BadRequest("invalid_state", "只有已禁用账号可以启用")
	}
	user, err := s.users.SetUserStatus(ctx, targetID, entity.StatusActive, false)
	if err != nil {
		return nil, err
	}
	_ = s.users.WriteAudit(ctx, &actorID, "user.enable", "user", targetID.String(), map[string]any{"username": target.Username}, ip)
	return user, nil
}

// ResetPassword sets a random password shown once and revokes all sessions.
func (s *Service) ResetPassword(ctx context.Context, actorID, targetID uuid.UUID, ip string) (*entity.User, string, error) {
	target, err := s.users.UserByID(ctx, targetID)
	if err != nil {
		return nil, "", err
	}
	password, err := entity.GeneratePassword(24)
	if err != nil {
		return nil, "", err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, "", err
	}
	user, err := s.users.ResetPassword(ctx, targetID, hash)
	if err != nil {
		return nil, "", err
	}
	_ = s.users.WriteAudit(ctx, &actorID, "user.reset_password", "user", targetID.String(), map[string]any{"username": target.Username}, ip)
	return user, password, nil
}

// ListAuditLogs returns recent administrator actions.
func (s *Service) ListAuditLogs(ctx context.Context, limit, offset int) ([]entity.AuditLog, error) {
	if limit < 1 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	return s.users.ListAuditLogs(ctx, limit, offset)
}
