// Package auth handles authentication HTTP endpoints.
package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/great-magician-01/bard/internal/config"
	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/handler/httputil"
	"github.com/great-magician-01/bard/internal/logger"
	"github.com/great-magician-01/bard/internal/mapper"
	"github.com/great-magician-01/bard/internal/middleware"
	authservice "github.com/great-magician-01/bard/internal/service/auth"
)

type loginFailure struct {
	count int
	last  time.Time
}

// Handler owns the dependencies for authentication endpoints.
type Handler struct {
	auth       *authservice.Service
	cfg        config.Config
	log        *logger.Logger
	registerIP *middleware.Limiter
	loginLimit *middleware.Limiter
	mu         sync.Mutex
	failures   map[string]*loginFailure
}

// New builds the authentication handler.
func New(service *authservice.Service, cfg config.Config, log *logger.Logger) *Handler {
	return &Handler{
		auth:       service,
		cfg:        cfg,
		log:        log,
		registerIP: middleware.NewLimiter(5, time.Hour),
		loginLimit: middleware.NewLimiter(10, 10*time.Minute),
		failures:   map[string]*loginFailure{},
	}
}

func loginKey(username, ip string) string {
	sum := sha256.Sum256([]byte(entity.NormalizeUsername(username) + "|" + ip))
	return hex.EncodeToString(sum[:])
}

func (h *Handler) backoff(key string) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	f, ok := h.failures[key]
	if !ok || f.count < 3 {
		return 0
	}
	shift := f.count - 3
	if shift > 5 {
		shift = 5
	}
	wait := time.Duration(1<<uint(shift)) * time.Second
	if elapsed := time.Since(f.last); elapsed < wait {
		return wait - elapsed
	}
	return 0
}

func (h *Handler) recordFailure(key string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f, ok := h.failures[key]
	if !ok {
		f = &loginFailure{}
		h.failures[key] = f
	}
	if f.count < 20 {
		f.count++
	}
	f.last = time.Now()
}

func (h *Handler) clearFailure(key string) {
	h.mu.Lock()
	delete(h.failures, key)
	h.mu.Unlock()
}

func (h *Handler) Register(c *gin.Context) {
	if ok, retry := h.registerIP.Allow(middleware.KeyFromIP(c)); !ok {
		middleware.RetryAfter(c, int(retry.Seconds())+1)
		httputil.Fail(c, http.StatusTooManyRequests, "rate_limited", "注册过于频繁，请稍后再试")
		return
	}
	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	user, err := h.auth.Register(c.Request.Context(), req.Username, req.DisplayName, req.Password)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"user": mapper.User(user)})
}

func (h *Handler) Login(c *gin.Context) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	key := loginKey(req.Username, c.ClientIP())
	if wait := h.backoff(key); wait > 0 {
		middleware.RetryAfter(c, int(wait.Seconds())+1)
		httputil.Fail(c, http.StatusTooManyRequests, "rate_limited", "登录失败次数过多，请稍后再试")
		return
	}
	if ok, retry := h.loginLimit.Allow(key); !ok {
		middleware.RetryAfter(c, int(retry.Seconds())+1)
		httputil.Fail(c, http.StatusTooManyRequests, "rate_limited", "登录尝试过于频繁，请稍后再试")
		return
	}
	user, token, err := h.auth.Login(c.Request.Context(), req.Username, req.Password, c.ClientIP(), c.Request.UserAgent())
	if err != nil {
		var apiErr *entity.APIError
		if errors.As(err, &apiErr) && apiErr.Code == "invalid_credentials" {
			h.recordFailure(key)
		}
		httputil.Error(c, h.log, err)
		return
	}
	h.clearFailure(key)
	h.loginLimit.Reset(key)
	h.setSessionCookie(c, token)
	c.JSON(http.StatusOK, gin.H{"user": mapper.User(user)})
}

func (h *Handler) Logout(c *gin.Context) {
	if cookie, err := c.Request.Cookie(middleware.SessionCookie); err == nil && cookie.Value != "" {
		if err := h.auth.Logout(c.Request.Context(), cookie.Value); err != nil {
			httputil.Error(c, h.log, err)
			return
		}
	}
	h.clearSessionCookie(c)
	c.Status(http.StatusNoContent)
}

// Me reports the signed-in user or a null user for guests, always with 200.
func (h *Handler) Me(c *gin.Context) {
	user := middleware.CurrentUser(c)
	if user == nil {
		c.JSON(http.StatusOK, gin.H{"user": nil})
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": mapper.User(user)})
}

func (h *Handler) ChangePassword(c *gin.Context) {
	user := middleware.MustUser(c)
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	token := ""
	if cookie, err := c.Request.Cookie(middleware.SessionCookie); err == nil {
		token = cookie.Value
	}
	if err := h.auth.ChangePassword(c.Request.Context(), user.ID, token, req.CurrentPassword, req.NewPassword); err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) setSessionCookie(c *gin.Context, token string) {
	maxAge := int(h.cfg.SessionTTL.Seconds())
	if maxAge <= 0 {
		maxAge = 7 * 24 * 3600
	}
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(middleware.SessionCookie, token, maxAge, "/", "", h.cfg.CookieSecure, true)
}

func (h *Handler) clearSessionCookie(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(middleware.SessionCookie, "", -1, "/", "", h.cfg.CookieSecure, true)
}

var _ = strings.TrimSpace
