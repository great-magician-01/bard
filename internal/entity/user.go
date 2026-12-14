package entity

import (
	"crypto/rand"
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	RoleAdmin = "admin"
	RoleUser  = "user"

	StatusPending  = "pending"
	StatusActive   = "active"
	StatusDisabled = "disabled"
)

var (
	usernamePattern  = regexp.MustCompile("^[A-Za-z0-9_-]{3,32}$")
	passwordAlphabet = []byte("ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789")
)

// User is an authenticated account.
type User struct {
	ID                 uuid.UUID
	Username           string
	DisplayName        string
	PasswordHash       string
	Role               string
	Status             string
	MustChangePassword bool
	ApprovedBy         *uuid.UUID
	ApprovedAt         *time.Time
	LastLoginAt        *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// Session is one active browser login.
type Session struct {
	ID        uuid.UUID
	TokenHash string
	UserID    uuid.UUID
	IP        string
	UserAgent string
	ExpiresAt time.Time
	RevokedAt *time.Time
	CreatedAt time.Time
}

// AuditLog is one administrator action record.
type AuditLog struct {
	ID         int64
	ActorID    *uuid.UUID
	ActorName  string
	Action     string
	TargetType string
	TargetID   string
	Detail     map[string]any
	IP         string
	CreatedAt  time.Time
}

// ValidUsername reports whether a username matches the allowed character set.
func ValidUsername(username string) bool {
	return usernamePattern.MatchString(username)
}

// NormalizeUsername returns the canonical lower-case form used for uniqueness.
func NormalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

// ValidPassword reports whether a password is at least 10 characters.
func ValidPassword(password string) bool {
	n := len([]rune(password))
	return n >= 10 && n <= 128
}

// ValidDisplayName trims and validates a display name (empty is allowed).
func ValidDisplayName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if len([]rune(name)) > 64 {
		return "", false
	}
	return name, true
}

// GeneratePassword returns a random password drawn from an unambiguous alphabet.
func GeneratePassword(length int) (string, error) {
	if length < 8 {
		length = 8
	}
	out := make([]byte, length)
	for i := range out {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(passwordAlphabet))))
		if err != nil {
			return "", err
		}
		out[i] = passwordAlphabet[n.Int64()]
	}
	return string(out), nil
}
