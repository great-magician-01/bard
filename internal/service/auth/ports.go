package auth

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/great-magician-01/bard/internal/entity"
)

// UserStore is the persistence port of the authentication use cases.
type UserStore interface {
	CreateUser(ctx context.Context, username, displayName, passwordHash, role, status string, mustChange bool) (*entity.User, error)
	UserByUsername(ctx context.Context, username string) (*entity.User, error)
	UserByID(ctx context.Context, id uuid.UUID) (*entity.User, error)
	CreateSession(ctx context.Context, userID uuid.UUID, tokenHash, ip, userAgent string, expiresAt time.Time) error
	UserBySession(ctx context.Context, tokenHash string, now time.Time) (*entity.User, time.Time, error)
	ExtendSession(ctx context.Context, tokenHash string, newExpiry time.Time) error
	DeleteSession(ctx context.Context, tokenHash string) error
	DeleteOtherSessions(ctx context.Context, userID uuid.UUID, keepTokenHash string) error
	UpdatePassword(ctx context.Context, userID uuid.UUID, passwordHash string, mustChange bool) error
	TouchLastLogin(ctx context.Context, userID uuid.UUID) error
	AdminExists(ctx context.Context) (bool, error)
	CreateInitialAdmin(ctx context.Context, username, displayName, passwordHash string) (*entity.User, bool, error)
	ListUsers(ctx context.Context, status string) ([]entity.User, error)
	ApproveUser(ctx context.Context, id, actorID uuid.UUID) (*entity.User, error)
	SetUserStatus(ctx context.Context, id uuid.UUID, status string, revokeSessions bool) (*entity.User, error)
	ResetPassword(ctx context.Context, id uuid.UUID, passwordHash string) (*entity.User, error)
	WriteAudit(ctx context.Context, actorID *uuid.UUID, action, targetType, targetID string, detail any, ip string) error
	ListAuditLogs(ctx context.Context, limit, offset int) ([]entity.AuditLog, error)
}
