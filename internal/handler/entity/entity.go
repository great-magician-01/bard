// Package entity handles single-entity and foreshadowing endpoints.
package entity

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/great-magician-01/bard/internal/handler/httputil"
	"github.com/great-magician-01/bard/internal/logger"
	"github.com/great-magician-01/bard/internal/mapper"
	"github.com/great-magician-01/bard/internal/middleware"
	entityservice "github.com/great-magician-01/bard/internal/service/entity"
)

// Handler owns entity and foreshadowing endpoints.
type Handler struct {
	entities *entityservice.Service
	log      *logger.Logger
}

// New builds the entity handler.
func New(entities *entityservice.Service, log *logger.Logger) *Handler {
	return &Handler{entities: entities, log: log}
}

func (h *Handler) Get(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	detail, err := h.entities.Get(c.Request.Context(), user.ID, id)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"entity": mapper.EntityDetail(detail)})
}

func (h *Handler) Update(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Name       *string         `json:"name"`
		Aliases    *[]string       `json:"aliases"`
		Summary    *string         `json:"summary"`
		Attributes *map[string]any `json:"attributes"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	e, err := h.entities.Update(c.Request.Context(), user.ID, id, entityservice.EntityPatch{
		Name: req.Name, Aliases: req.Aliases, Summary: req.Summary, Attributes: req.Attributes,
	})
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"entity": mapper.Entity(e)})
}

func (h *Handler) Delete(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	if err := h.entities.Archive(c.Request.Context(), user.ID, id); err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) Verify(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	e, err := h.entities.Verify(c.Request.Context(), user.ID, id)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"entity": mapper.Entity(e)})
}

func (h *Handler) Merge(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		TargetID string `json:"target_id"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	targetID, err := uuid.Parse(req.TargetID)
	if err != nil {
		httputil.Fail(c, http.StatusBadRequest, "invalid_request", "无效的目标实体 ID")
		return
	}
	e, err := h.entities.Merge(c.Request.Context(), user.ID, id, targetID)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"entity": mapper.Entity(e)})
}

func (h *Handler) PatchForeshadowing(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Title            *string `json:"title"`
		Description      *string `json:"description"`
		ExpectedPayoff   *string `json:"expected_payoff"`
		Status           *string `json:"status"`
		PayoffDocumentID *string `json:"payoff_document_id"`
		PayoffBlockID    *string `json:"payoff_block_id"`
		PayoffQuote      *string `json:"payoff_quote"`
		PayoffDetected   *bool   `json:"payoff_detected"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	patch := entityservice.ForeshadowPatch{
		Title: req.Title, Description: req.Description, ExpectedPayoff: req.ExpectedPayoff,
		Status: req.Status, PayoffBlockID: req.PayoffBlockID, PayoffQuote: req.PayoffQuote,
		PayoffDetected: req.PayoffDetected,
	}
	if req.PayoffDocumentID != nil {
		if *req.PayoffDocumentID != "" {
			pid, err := uuid.Parse(*req.PayoffDocumentID)
			if err != nil {
				httputil.Fail(c, http.StatusBadRequest, "invalid_request", "无效的文档 ID")
				return
			}
			patch.PayoffDocumentID = &pid
		}
	}
	f, err := h.entities.PatchForeshadowing(c.Request.Context(), user.ID, id, patch)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"foreshadowing": mapper.Foreshadowing(f)})
}

func (h *Handler) DeleteForeshadowing(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	if err := h.entities.DeleteForeshadowing(c.Request.Context(), user.ID, id); err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.Status(http.StatusNoContent)
}
