// Package document handles document CRUD, save protocol, history and review endpoints.
package document

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	aiservice "github.com/great-magician-01/bard/internal/ai"
	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/handler/httputil"
	"github.com/great-magician-01/bard/internal/logger"
	"github.com/great-magician-01/bard/internal/mapper"
	"github.com/great-magician-01/bard/internal/middleware"
	documentservice "github.com/great-magician-01/bard/internal/service/document"
	plotservice "github.com/great-magician-01/bard/internal/service/plot"
	projectservice "github.com/great-magician-01/bard/internal/service/project"
	reviewservice "github.com/great-magician-01/bard/internal/service/review"
)

// Handler owns document endpoints.
type Handler struct {
	docs     *documentservice.Service
	review   *reviewservice.Service
	plot     *plotservice.Service
	projects *projectservice.Service
	ai       *aiservice.Service
	log      *logger.Logger
}

// New builds the document handler.
func New(docs *documentservice.Service, review *reviewservice.Service, plot *plotservice.Service,
	projects *projectservice.Service, ai *aiservice.Service, log *logger.Logger) *Handler {
	return &Handler{docs: docs, review: review, plot: plot, projects: projects, ai: ai, log: log}
}

func (h *Handler) refreshRulesForDoc(ownerID uuid.UUID, docID uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.Background(), 15e9)
	defer cancel()
	doc, err := h.docs.Get(ctx, ownerID, docID)
	if err != nil {
		return
	}
	kind, err := h.projects.Kind(ctx, ownerID, doc.ProjectID)
	if err != nil {
		return
	}
	if doc.Kind == entity.DocNumeric {
		if err := h.review.RefreshNumericDocument(ctx, doc.ProjectID, doc.ID); err != nil {
			h.log.Warn("numeric rules refresh failed", "error", err)
		}
		return
	}
	if kind == entity.ProjectGame && (doc.Kind == entity.DocScene || doc.Kind == entity.DocPlot) {
		if err := h.plot.Revalidate(ctx, doc.ProjectID); err != nil {
			h.log.Warn("plot rules refresh failed", "error", err)
		}
	}
}

func (h *Handler) Create(c *gin.Context) {
	user := middleware.MustUser(c)
	var req struct {
		ProjectID uuid.UUID       `json:"project_id"`
		ParentID  *uuid.UUID      `json:"parent_id"`
		Kind      string          `json:"kind"`
		Title     string          `json:"title"`
		Content   json.RawMessage `json:"content"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	doc, err := h.docs.Create(c.Request.Context(), user.ID, documentservice.CreateInput{
		ProjectID: req.ProjectID, ParentID: req.ParentID, Kind: req.Kind, Title: req.Title, Content: req.Content,
	})
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	h.refreshRulesForDoc(user.ID, doc.ID)
	c.JSON(http.StatusCreated, gin.H{"document": mapper.DocumentFull(doc)})
}

func (h *Handler) Get(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	doc, err := h.docs.Get(c.Request.Context(), user.ID, id)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"document": mapper.DocumentFull(doc)})
}

func (h *Handler) Save(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		BaseRev int             `json:"base_rev"`
		Content json.RawMessage `json:"content"`
		Source  string          `json:"source"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	res, err := h.docs.Save(c.Request.Context(), user.ID, id, req.BaseRev, req.Content, req.Source, user.ID)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	if res.Conflict {
		c.JSON(http.StatusConflict, gin.H{
			"error":       gin.H{"code": "conflict", "message": "文档已被其他会话修改，请先处理冲突"},
			"current_rev": res.CurrentRev, "updated_at": res.UpdatedAt,
		})
		return
	}
	if res.Unchanged {
		c.JSON(http.StatusOK, gin.H{"unchanged": true, "rev": res.Rev})
		return
	}
	h.refreshRulesForDoc(user.ID, id)
	c.JSON(http.StatusOK, gin.H{
		"rev": res.Rev, "content_hash": res.ContentHash, "word_count": res.WordCount,
		"updated_at": res.UpdatedAt, "analysis_state": res.AnalysisState,
	})
}

func (h *Handler) PatchMeta(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Title *string         `json:"title"`
		Meta  json.RawMessage `json:"meta"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	doc, err := h.docs.PatchMeta(c.Request.Context(), user.ID, id, req.Title, req.Meta)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	h.refreshRulesForDoc(user.ID, id)
	c.JSON(http.StatusOK, gin.H{"document": mapper.DocumentFull(doc)})
}

func (h *Handler) Move(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		ParentID *string    `json:"parent_id"`
		BeforeID *uuid.UUID `json:"before_id"`
		AfterID  *uuid.UUID `json:"after_id"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	var parentID *uuid.UUID
	if req.ParentID != nil && *req.ParentID != "" {
		parsed, err := uuid.Parse(*req.ParentID)
		if err != nil {
			httputil.Fail(c, http.StatusBadRequest, "invalid_request", "无效的父节点 ID")
			return
		}
		parentID = &parsed
	}
	doc, err := h.docs.Move(c.Request.Context(), user.ID, id, documentservice.MoveInput{
		ParentID: parentID, BeforeID: req.BeforeID, AfterID: req.AfterID,
	})
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	h.refreshRulesForDoc(user.ID, id)
	c.JSON(http.StatusOK, gin.H{"document": mapper.DocumentFull(doc)})
}

func (h *Handler) Delete(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	doc, err := h.docs.Get(c.Request.Context(), user.ID, id)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	if err := h.docs.Delete(c.Request.Context(), user.ID, id); err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	if kind, kerr := h.projects.Kind(c.Request.Context(), user.ID, doc.ProjectID); kerr == nil && kind == entity.ProjectGame {
		if rerr := h.plot.Revalidate(c.Request.Context(), doc.ProjectID); rerr != nil {
			h.log.Warn("plot rules refresh failed", "error", rerr)
		}
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) Untrash(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	doc, err := h.docs.Untrash(c.Request.Context(), user.ID, id)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"document": mapper.DocumentFull(doc)})
}

func (h *Handler) Revisions(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	before := httputil.QueryInt(c, "before_rev", 0, 0, 10000000)
	limit := httputil.QueryInt(c, "limit", 50, 1, 200)
	list, err := h.docs.Revisions(c.Request.Context(), user.ID, id, before, limit)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.Revisions(list)})
}

func (h *Handler) GetRevision(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	rev, err := h.docs.GetRevision(c.Request.Context(), user.ID, id)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"revision": mapper.Revision(rev, true)})
}

func (h *Handler) Snapshot(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Label string `json:"label"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	res, err := h.docs.Snapshot(c.Request.Context(), user.ID, id, req.Label, user.ID)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"revision_id": res.RevisionID, "rev": res.Rev, "label": res.Label,
		"word_count": res.WordCount, "created_at": res.CreatedAt, "updated_at": res.UpdatedAt,
	})
}

func (h *Handler) Restore(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		RevisionID uuid.UUID `json:"revision_id"`
		BaseRev    *int      `json:"base_rev"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	res, err := h.docs.Restore(c.Request.Context(), user.ID, id, req.RevisionID, req.BaseRev, user.ID)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	if res.Conflict {
		c.JSON(http.StatusConflict, gin.H{
			"error":       gin.H{"code": "conflict", "message": "文档已被其他会话修改，请先处理冲突"},
			"current_rev": res.CurrentRev, "updated_at": res.UpdatedAt,
		})
		return
	}
	h.refreshRulesForDoc(user.ID, id)
	c.JSON(http.StatusOK, gin.H{
		"rev": res.Rev, "content_hash": res.ContentHash, "word_count": res.WordCount,
		"updated_at": res.UpdatedAt, "analysis_state": res.AnalysisState,
	})
}

func (h *Handler) Analyze(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	job, err := h.docs.Analyze(c.Request.Context(), user.ID, id, user.ID)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"job_id": job.ID, "job": mapper.Job(job), "analysis_state": "queued"})
}

func (h *Handler) Findings(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	list, err := h.review.ListFindings(c.Request.Context(), user.ID, id, c.Query("status"))
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.Findings(list)})
}

func (h *Handler) PatchFinding(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Status     string `json:"status"`
		StatusNote string `json:"status_note"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	f, err := h.review.UpdateFinding(c.Request.Context(), user.ID, id, req.Status, req.StatusNote, user.ID)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"finding": mapper.Finding(f)})
}

func (h *Handler) Suggestions(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	list, err := h.ai.ListSuggestions(c.Request.Context(), user.ID, id)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.Suggestions(list)})
}

func (h *Handler) PatchSuggestion(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Status string `json:"status"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	sg, err := h.ai.UpdateSuggestionStatus(c.Request.Context(), user.ID, id, req.Status)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"suggestion": mapper.Suggestion(sg)})
}

var _ = errors.Is
