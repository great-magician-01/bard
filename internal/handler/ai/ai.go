// Package ai handles inline assistance streaming, review/art job submission,
// job polling and asset prompt endpoints.
package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	aiservice "github.com/great-magician-01/bard/internal/ai"
	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/handler/httputil"
	"github.com/great-magician-01/bard/internal/jobs"
	"github.com/great-magician-01/bard/internal/logger"
	"github.com/great-magician-01/bard/internal/mapper"
	"github.com/great-magician-01/bard/internal/middleware"
)

// Handler owns AI-related HTTP endpoints.
type Handler struct {
	ai    *aiservice.Service
	queue *jobs.Queue
	pool  *pgxpool.Pool
	log   *logger.Logger
}

// New builds the AI handler.
func New(ai *aiservice.Service, queue *jobs.Queue, pool *pgxpool.Pool, log *logger.Logger) *Handler {
	return &Handler{ai: ai, queue: queue, pool: pool, log: log}
}

// Assist streams inline suggestions over SSE (delta, done, error events).
func (h *Handler) Assist(c *gin.Context) {
	user := middleware.MustUser(c)
	var req struct {
		DocumentID    uuid.UUID `json:"document_id"`
		BaseRev       int       `json:"base_rev"`
		Kind          string    `json:"kind"`
		BlockID       string    `json:"block_id"`
		Selection     string    `json:"selection"`
		Instruction   string    `json:"instruction"`
		VoiceEntityID string    `json:"voice_entity_id"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	flusher, _ := c.Writer.(http.Flusher)
	write := func(v any) error {
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(c.Writer, "data: %s\n\n", data); err != nil {
			return err
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	}
	if flusher != nil {
		flusher.Flush()
	}
	res, err := h.ai.Assist(c.Request.Context(), aiservice.AssistRequest{
		UserID: user.ID, DocumentID: req.DocumentID, BaseRev: req.BaseRev, Kind: req.Kind,
		BlockID: req.BlockID, Selection: req.Selection, Instruction: req.Instruction, VoiceEntityID: req.VoiceEntityID,
	}, func(delta string) error {
		return write(gin.H{"type": "delta", "text": delta})
	})
	if err != nil {
		if c.Request.Context().Err() != nil {
			return
		}
		code, message := "internal_error", "服务器内部错误"
		var apiErr *entity.APIError
		if errors.As(err, &apiErr) {
			code, message = apiErr.Code, apiErr.Message
		} else if h.log != nil {
			h.log.Error("assist failed", "error", err)
		}
		_ = write(gin.H{"type": "error", "code": code, "message": message})
		return
	}
	_ = write(gin.H{
		"type": "done", "suggestion_id": res.SuggestionID, "model": res.Model,
		"tokens_in": res.TokensIn, "tokens_out": res.TokensOut,
	})
}

func (h *Handler) Review(c *gin.Context) {
	user := middleware.MustUser(c)
	var req struct {
		DocumentID uuid.UUID `json:"document_id"`
		Groups     []string  `json:"groups"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	enqueued, err := h.ai.EnqueueReview(c.Request.Context(), user.ID, req.DocumentID, req.Groups, user.ID)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	ids := make([]string, 0, len(enqueued))
	list := make([]mapper.JobJSON, 0, len(enqueued))
	for _, job := range enqueued {
		ids = append(ids, job.ID.String())
		list = append(list, mapper.Job(job))
	}
	c.JSON(http.StatusAccepted, gin.H{"job_ids": ids, "jobs": list})
}

func (h *Handler) ArtPrompts(c *gin.Context) {
	user := middleware.MustUser(c)
	var req struct {
		ProjectID uuid.UUID `json:"project_id"`
		EntityIDs []string  `json:"entity_ids"`
		AssetType string    `json:"asset_type"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	ids := make([]uuid.UUID, 0, len(req.EntityIDs))
	for _, raw := range req.EntityIDs {
		id, err := uuid.Parse(raw)
		if err != nil {
			httputil.Fail(c, http.StatusBadRequest, "invalid_request", "无效的实体 ID")
			return
		}
		ids = append(ids, id)
	}
	job, err := h.ai.EnqueueArtPrompts(c.Request.Context(), user.ID, req.ProjectID, ids, req.AssetType, user.ID)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"job_id": job.ID, "job": mapper.Job(job)})
}

func (h *Handler) ownedJob(c *gin.Context, id uuid.UUID) bool {
	user := middleware.MustUser(c)
	var exists bool
	if err := h.pool.QueryRow(c.Request.Context(), `SELECT EXISTS (SELECT 1 FROM ai_jobs j JOIN projects p ON p.id = j.project_id
		WHERE j.id = $1 AND p.owner_id = $2)`, id, user.ID).Scan(&exists); err != nil {
		httputil.Error(c, h.log, err)
		return false
	}
	if !exists {
		httputil.Fail(c, http.StatusNotFound, "not_found", "任务不存在")
		return false
	}
	return true
}

func (h *Handler) GetJob(c *gin.Context) {
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	if !h.ownedJob(c, id) {
		return
	}
	job, err := h.queue.Get(c.Request.Context(), id)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"job": mapper.Job(job)})
}

// CancelJob cancels a queued job. Canceling a queued extraction also clears
// the document's analysis state and emits analysis.cancelled.
func (h *Handler) CancelJob(c *gin.Context) {
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	user := middleware.MustUser(c)
	job, err := h.ai.CancelJob(c.Request.Context(), user.ID, id)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"job": mapper.Job(job)})
}

func (h *Handler) ListAssetPrompts(c *gin.Context) {
	user := middleware.MustUser(c)
	projectID, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	list, err := h.ai.ListAssetPrompts(c.Request.Context(), user.ID, projectID, c.Query("asset_type"), c.Query("status"))
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.AssetPrompts(list)})
}

func (h *Handler) PatchAssetPrompt(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Status     *string `json:"status"`
		ResultPath *string `json:"result_path"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	p, err := h.ai.UpdateAssetPrompt(c.Request.Context(), user.ID, id, aiservice.AssetPromptPatch{
		Status: req.Status, ResultPath: req.ResultPath,
	})
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"prompt": mapper.AssetPrompt(p)})
}

func (h *Handler) DeleteAssetPrompt(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	if err := h.ai.DeleteAssetPrompt(c.Request.Context(), user.ID, id); err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.Status(http.StatusNoContent)
}
