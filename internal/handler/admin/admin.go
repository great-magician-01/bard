// Package admin handles administrator-only endpoints.
package admin

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/handler/httputil"
	"github.com/great-magician-01/bard/internal/logger"
	"github.com/great-magician-01/bard/internal/mapper"
	"github.com/great-magician-01/bard/internal/middleware"
	adminservice "github.com/great-magician-01/bard/internal/service/admin"
	authservice "github.com/great-magician-01/bard/internal/service/auth"
)

// Handler owns administrator endpoints.
type Handler struct {
	admin *adminservice.Service
	auth  *authservice.Service
	log   *logger.Logger
}

// New builds the admin handler.
func New(admin *adminservice.Service, auth *authservice.Service, log *logger.Logger) *Handler {
	return &Handler{admin: admin, auth: auth, log: log}
}

func (h *Handler) Users(c *gin.Context) {
	users, err := h.auth.ListUsers(c.Request.Context(), c.Query("status"))
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	status := c.Query("status")
	if status == "" {
		all, _ := h.auth.ListUsers(c.Request.Context(), "")
		counts := map[string]int{"pending": 0, "active": 0, "disabled": 0}
		for _, u := range all {
			counts[u.Status]++
		}
		c.JSON(http.StatusOK, gin.H{"items": mapper.Users(users), "counts": counts})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.Users(users)})
}

func (h *Handler) ApproveUser(c *gin.Context) {
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	actor := middleware.MustUser(c)
	user, err := h.auth.ApproveUser(c.Request.Context(), actor.ID, id, c.ClientIP())
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": mapper.User(user)})
}

func (h *Handler) DisableUser(c *gin.Context) {
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	actor := middleware.MustUser(c)
	user, err := h.auth.DisableUser(c.Request.Context(), actor.ID, id, c.ClientIP())
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": mapper.User(user)})
}

func (h *Handler) EnableUser(c *gin.Context) {
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	actor := middleware.MustUser(c)
	user, err := h.auth.EnableUser(c.Request.Context(), actor.ID, id, c.ClientIP())
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": mapper.User(user)})
}

func (h *Handler) ResetPassword(c *gin.Context) {
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	actor := middleware.MustUser(c)
	user, password, err := h.auth.ResetPassword(c.Request.Context(), actor.ID, id, c.ClientIP())
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": mapper.User(user), "password": password})
}

func (h *Handler) AuditLogs(c *gin.Context) {
	limit := httputil.QueryInt(c, "limit", 50, 1, 200)
	offset := httputil.QueryInt(c, "offset", 0, 0, 100000)
	logs, err := h.auth.ListAuditLogs(c.Request.Context(), limit, offset)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.AuditLogs(logs)})
}

func (h *Handler) ListProfiles(c *gin.Context) {
	profiles, err := h.admin.ListProfiles(c.Request.Context())
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.Profiles(profiles)})
}

func (h *Handler) CreateProfile(c *gin.Context) {
	var req struct {
		Name         string              `json:"name"`
		BaseURL      string              `json:"base_url"`
		APIKey       string              `json:"api_key"`
		Model        string              `json:"model"`
		Capabilities entity.Capabilities `json:"capabilities"`
		Enabled      *bool               `json:"enabled"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	actor := middleware.MustUser(c)
	profile, err := h.admin.CreateProfile(c.Request.Context(), actor.ID, adminservice.ProfileInput{
		Name: req.Name, BaseURL: req.BaseURL, APIKey: req.APIKey, Model: req.Model,
		Capabilities: req.Capabilities, Enabled: enabled,
	}, c.ClientIP())
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"profile": mapper.Profile(profile)})
}

func (h *Handler) UpdateProfile(c *gin.Context) {
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Name         *string              `json:"name"`
		BaseURL      *string              `json:"base_url"`
		APIKey       *string              `json:"api_key"`
		Model        *string              `json:"model"`
		Capabilities *entity.Capabilities `json:"capabilities"`
		Enabled      *bool                `json:"enabled"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	actor := middleware.MustUser(c)
	profile, err := h.admin.UpdateProfile(c.Request.Context(), actor.ID, id, adminservice.ProfilePatch{
		Name: req.Name, BaseURL: req.BaseURL, APIKey: req.APIKey, Model: req.Model,
		Capabilities: req.Capabilities, Enabled: req.Enabled,
	}, c.ClientIP())
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"profile": mapper.Profile(profile)})
}

func (h *Handler) DeleteProfile(c *gin.Context) {
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	actor := middleware.MustUser(c)
	if err := h.admin.DeleteProfile(c.Request.Context(), actor.ID, id, c.ClientIP()); err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) GetBindings(c *gin.Context) {
	bindings, err := h.admin.ListBindings(c.Request.Context())
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.Bindings(bindings)})
}

func (h *Handler) PutBindings(c *gin.Context) {
	var req struct {
		Items []struct {
			Purpose   string `json:"purpose"`
			ProfileID string `json:"profile_id"`
		} `json:"items"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	inputs := make([]adminservice.BindingInput, 0, len(req.Items))
	for _, it := range req.Items {
		pid, err := uuid.Parse(it.ProfileID)
		if err != nil {
			httputil.Fail(c, http.StatusBadRequest, "invalid_request", "无效的模型档案 ID")
			return
		}
		inputs = append(inputs, adminservice.BindingInput{Purpose: it.Purpose, ProfileID: pid})
	}
	actor := middleware.MustUser(c)
	if err := h.admin.ReplaceBindings(c.Request.Context(), actor.ID, inputs, c.ClientIP()); err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	bindings, err := h.admin.ListBindings(c.Request.Context())
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.Bindings(bindings)})
}

func (h *Handler) Usage(c *gin.Context) {
	now := time.Now().In(time.Local)
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local)
	if m := c.Query("month"); m != "" {
		parsed, err := time.ParseInLocation("2006-01", m, time.Local)
		if err != nil {
			httputil.Fail(c, http.StatusBadRequest, "invalid_request", "月份格式应为 YYYY-MM")
			return
		}
		start = parsed
	}
	end := start.AddDate(0, 1, 0)
	totals, byProject, byPurpose, err := h.admin.UsageSummary(c.Request.Context(), start.Format(time.RFC3339), end.Format(time.RFC3339))
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	if byProject == nil {
		byProject = []entity.UsageBreakdown{}
	}
	if byPurpose == nil {
		byPurpose = []entity.UsageBreakdown{}
	}
	c.JSON(http.StatusOK, gin.H{
		"month": start.Format("2006-01"), "totals": totals,
		"by_project": byProject, "by_purpose": byPurpose,
	})
}
