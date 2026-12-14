// Package project handles project, tree, entity-list, plot, search and SSE endpoints.
package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	aiservice "github.com/great-magician-01/bard/internal/ai"
	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/events"
	"github.com/great-magician-01/bard/internal/handler/httputil"
	"github.com/great-magician-01/bard/internal/logger"
	"github.com/great-magician-01/bard/internal/mapper"
	"github.com/great-magician-01/bard/internal/middleware"
	documentservice "github.com/great-magician-01/bard/internal/service/document"
	entityservice "github.com/great-magician-01/bard/internal/service/entity"
	plotservice "github.com/great-magician-01/bard/internal/service/plot"
	projectservice "github.com/great-magician-01/bard/internal/service/project"
)

// Handler owns project-level endpoints.
type Handler struct {
	projects *projectservice.Service
	docs     *documentservice.Service
	entities *entityservice.Service
	plot     *plotservice.Service
	ai       *aiservice.Service
	bus      *events.Bus
	log      *logger.Logger
}

// New builds the project handler.
func New(projects *projectservice.Service, docs *documentservice.Service, entities *entityservice.Service,
	plot *plotservice.Service, ai *aiservice.Service, bus *events.Bus, log *logger.Logger) *Handler {
	return &Handler{projects: projects, docs: docs, entities: entities, plot: plot, ai: ai, bus: bus, log: log}
}

func (h *Handler) List(c *gin.Context) {
	user := middleware.MustUser(c)
	items, err := h.projects.List(c.Request.Context(), user.ID)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.ProjectItems(items)})
}

func (h *Handler) Create(c *gin.Context) {
	user := middleware.MustUser(c)
	var req struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	p, err := h.projects.Create(c.Request.Context(), user.ID, req.Name, req.Kind)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	// Starter structure so the binder is never empty.
	if p.Kind == entity.ProjectNovel {
		vol, verr := h.docs.Create(c.Request.Context(), user.ID, documentservice.CreateInput{ProjectID: p.ID, Kind: entity.DocVolume, Title: "第一卷"})
		if verr == nil {
			_, _ = h.docs.Create(c.Request.Context(), user.ID, documentservice.CreateInput{ProjectID: p.ID, ParentID: &vol.ID, Kind: entity.DocChapter, Title: "第 1 章"})
		}
	} else {
		plotDoc, perr := h.docs.Create(c.Request.Context(), user.ID, documentservice.CreateInput{ProjectID: p.ID, Kind: entity.DocPlot, Title: "主线"})
		if perr == nil {
			_, _ = h.docs.Create(c.Request.Context(), user.ID, documentservice.CreateInput{ProjectID: p.ID, ParentID: &plotDoc.ID, Kind: entity.DocScene, Title: "起点"})
		}
	}
	item, err := h.projects.GetWithStats(c.Request.Context(), user.ID, p.ID)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"project": mapper.ProjectItem(item)})
}

func (h *Handler) Get(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	item, err := h.projects.GetWithStats(c.Request.Context(), user.ID, id)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"project": mapper.ProjectItem(item)})
}

func (h *Handler) Update(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Name     *string `json:"name"`
		Settings *struct {
			DailyGoal           *int    `json:"daily_goal"`
			ArtStyleAnchor      *string `json:"art_style_anchor"`
			AIMonthlyTokenLimit *int    `json:"ai_monthly_token_limit"`
			CountPunctuation    *bool   `json:"count_punctuation"`
			ReviewProse         *bool   `json:"review_prose"`
		} `json:"settings"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	var patch *projectservice.SettingsPatch
	if req.Settings != nil {
		patch = &projectservice.SettingsPatch{
			DailyGoal: req.Settings.DailyGoal, ArtStyleAnchor: req.Settings.ArtStyleAnchor,
			AIMonthlyTokenLimit: req.Settings.AIMonthlyTokenLimit, CountPunctuation: req.Settings.CountPunctuation,
			ReviewProse: req.Settings.ReviewProse,
		}
	}
	if _, err := h.projects.Update(c.Request.Context(), user.ID, id, req.Name, patch); err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	item, err := h.projects.GetWithStats(c.Request.Context(), user.ID, id)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"project": mapper.ProjectItem(item)})
}

func (h *Handler) Delete(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	if err := h.projects.Delete(c.Request.Context(), user.ID, id); err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) Tree(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	trash := c.Query("trash") == "1" || c.Query("trash") == "true"
	nodes, err := h.docs.Tree(c.Request.Context(), user.ID, id, trash)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.Tree(nodes)})
}

func (h *Handler) Entities(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	list, err := h.entities.List(c.Request.Context(), user.ID, id, c.Query("kind"), c.Query("status"))
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.Entities(list)})
}

func (h *Handler) CreateEntity(c *gin.Context) {
	user := middleware.MustUser(c)
	projectID, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Kind       string         `json:"kind"`
		Name       string         `json:"name"`
		Aliases    []string       `json:"aliases"`
		Summary    string         `json:"summary"`
		Attributes map[string]any `json:"attributes"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	e, err := h.entities.Create(c.Request.Context(), user.ID, projectID, entityservice.EntityInput{
		Kind: req.Kind, Name: req.Name, Aliases: req.Aliases, Summary: req.Summary, Attributes: req.Attributes,
	})
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"entity": mapper.Entity(e)})
}

func parseOptionalUUIDQuery(c *gin.Context, name string) (*uuid.UUID, bool) {
	raw := c.Query(name)
	if raw == "" {
		return nil, true
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		httputil.Fail(c, http.StatusBadRequest, "invalid_request", "无效的 ID 参数")
		return nil, false
	}
	return &id, true
}

func (h *Handler) Mentions(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	entityID, ok := parseOptionalUUIDQuery(c, "entity_id")
	if !ok {
		return
	}
	list, err := h.entities.Mentions(c.Request.Context(), user.ID, id, entityID)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.MentionSummaries(list)})
}

func (h *Handler) Dialogue(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	entityID, ok := parseOptionalUUIDQuery(c, "entity_id")
	if !ok {
		return
	}
	list, err := h.entities.Dialogue(c.Request.Context(), user.ID, id, entityID)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.DialogueSummaries(list)})
}

func (h *Handler) Foreshadowing(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	list, err := h.entities.ListForeshadowing(c.Request.Context(), user.ID, id, c.Query("status"))
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": mapper.Foreshadowings(list)})
}

func (h *Handler) CreateForeshadowing(c *gin.Context) {
	user := middleware.MustUser(c)
	projectID, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Title           string     `json:"title"`
		Description     string     `json:"description"`
		SetupDocumentID *uuid.UUID `json:"setup_document_id"`
		SetupBlockID    string     `json:"setup_block_id"`
		SetupQuote      string     `json:"setup_quote"`
		ExpectedPayoff  string     `json:"expected_payoff"`
	}
	if !httputil.BindJSON(c, &req) {
		return
	}
	f, err := h.entities.CreateForeshadowing(c.Request.Context(), user.ID, projectID, entityservice.ForeshadowInput{
		Title: req.Title, Description: req.Description, SetupDocumentID: req.SetupDocumentID,
		SetupBlockID: req.SetupBlockID, SetupQuote: req.SetupQuote, ExpectedPayoff: req.ExpectedPayoff,
	})
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"foreshadowing": mapper.Foreshadowing(f)})
}

func (h *Handler) Search(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	res, err := h.entities.Search(c.Request.Context(), user.ID, id, c.Query("q"))
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, mapper.SearchResult(res))
}

func (h *Handler) Plot(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	view, err := h.plot.GetPlot(c.Request.Context(), user.ID, id)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, view)
}

func (h *Handler) ValidatePlot(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	proj, err := h.projects.Get(c.Request.Context(), user.ID, id)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	if proj.Kind != entity.ProjectGame {
		httputil.Fail(c, http.StatusBadRequest, "invalid_request", "只有游戏脚本项目有剧情图")
		return
	}
	if err := h.plot.Revalidate(c.Request.Context(), id); err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	view, err := h.plot.GetPlot(c.Request.Context(), user.ID, id)
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, view)
}

func (h *Handler) Usage(c *gin.Context) {
	user := middleware.MustUser(c)
	id, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	report, err := h.ai.ProjectUsage(c.Request.Context(), user.ID, id, c.Query("month"))
	if err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	c.JSON(http.StatusOK, report)
}

// Events streams project events over SSE with a 15-second keep-alive comment.
func (h *Handler) Events(c *gin.Context) {
	user := middleware.MustUser(c)
	projectID, ok := httputil.PathUUID(c, "id")
	if !ok {
		return
	}
	if _, err := h.projects.Get(c.Request.Context(), user.ID, projectID); err != nil {
		httputil.Error(c, h.log, err)
		return
	}
	ch, cancel := h.bus.Subscribe(projectID.String())
	defer cancel()
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	flusher, _ := c.Writer.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	ctx := c.Request.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(c.Writer, "data: %s\n\n", data); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		case <-ticker.C:
			if _, err := fmt.Fprint(c.Writer, ": ping\n\n"); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

var _ = context.Background
var _ = errors.Is
