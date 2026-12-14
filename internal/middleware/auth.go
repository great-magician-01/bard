// Package middleware holds HTTP-level guards shared by API routes.
package middleware

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/logger"
)

const (
	// SessionCookie is the browser cookie holding the opaque session token.
	SessionCookie = "bard_session"
	userKey       = "bard_user"
)

// UserResolver resolves an opaque session token.
type UserResolver interface {
	Resolve(ctx context.Context, token string) (*entity.User, error)
}

// CurrentUser returns the signed-in user, or nil for a guest.
func CurrentUser(c *gin.Context) *entity.User {
	value, ok := c.Get(userKey)
	if !ok {
		return nil
	}
	user, _ := value.(*entity.User)
	return user
}

// MustUser returns the user guaranteed by RequireUser.
func MustUser(c *gin.Context) *entity.User {
	return c.MustGet(userKey).(*entity.User)
}

func abortJSON(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"code": code, "message": message}})
}

// ResolveUser resolves API sessions while skipping non-API requests.
func ResolveUser(resolver UserResolver, log *logger.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		if path != "/api" && !strings.HasPrefix(path, "/api/") {
			c.Next()
			return
		}
		cookie, err := c.Request.Cookie(SessionCookie)
		if err == nil && cookie.Value != "" {
			user, err := resolver.Resolve(c.Request.Context(), cookie.Value)
			switch {
			case err == nil:
				c.Set(userKey, user)
			case errors.Is(err, entity.ErrNotFound):
				// Missing or expired session is simply a guest.
			default:
				log.Error("resolve session", "error", err)
				abortJSON(c, http.StatusServiceUnavailable, "unavailable", "服务暂时不可用，请稍后再试")
				return
			}
		}
		c.Next()
	}
}

// RequireUser rejects requests without a resolved session user.
func RequireUser(c *gin.Context) {
	if CurrentUser(c) == nil {
		abortJSON(c, http.StatusUnauthorized, "unauthorized", "请先登录")
		return
	}
	c.Next()
}

// RequireAdmin restricts a route to administrator sessions.
func RequireAdmin(c *gin.Context) {
	user := CurrentUser(c)
	if user == nil {
		abortJSON(c, http.StatusUnauthorized, "unauthorized", "请先登录")
		return
	}
	if user.Role != entity.RoleAdmin {
		abortJSON(c, http.StatusForbidden, "forbidden", "仅管理员可以访问后台")
		return
	}
	c.Next()
}

// RequirePasswordChanged blocks API use until a forced password change is done.
func RequirePasswordChanged(c *gin.Context) {
	user := CurrentUser(c)
	if user == nil || !user.MustChangePassword {
		c.Next()
		return
	}
	switch c.Request.URL.Path {
	case "/api/v1/auth/me", "/api/v1/auth/password", "/api/v1/auth/logout":
		c.Next()
		return
	}
	abortJSON(c, http.StatusForbidden, "must_change_password", "请先修改初始密码")
}
