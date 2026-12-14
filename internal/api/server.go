// Package api assembles the HTTP transport and registers all API routes.
package api

import (
	"context"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	aiservice "github.com/great-magician-01/bard/internal/ai"
	"github.com/great-magician-01/bard/internal/config"
	"github.com/great-magician-01/bard/internal/events"
	adminhandler "github.com/great-magician-01/bard/internal/handler/admin"
	aihandler "github.com/great-magician-01/bard/internal/handler/ai"
	authhandler "github.com/great-magician-01/bard/internal/handler/auth"
	documenthandler "github.com/great-magician-01/bard/internal/handler/document"
	entityhandler "github.com/great-magician-01/bard/internal/handler/entity"
	projecthandler "github.com/great-magician-01/bard/internal/handler/project"
	systemhandler "github.com/great-magician-01/bard/internal/handler/system"
	"github.com/great-magician-01/bard/internal/jobs"
	"github.com/great-magician-01/bard/internal/logger"
	"github.com/great-magician-01/bard/internal/middleware"
	adminservice "github.com/great-magician-01/bard/internal/service/admin"
	authservice "github.com/great-magician-01/bard/internal/service/auth"
	documentservice "github.com/great-magician-01/bard/internal/service/document"
	entityservice "github.com/great-magician-01/bard/internal/service/entity"
	plotservice "github.com/great-magician-01/bard/internal/service/plot"
	projectservice "github.com/great-magician-01/bard/internal/service/project"
	reviewservice "github.com/great-magician-01/bard/internal/service/review"
)

// Deps are the application services a request needs.
type Deps struct {
	Config   config.Config
	Logger   *logger.Logger
	Pool     *pgxpool.Pool
	Pinger   systemhandler.Pinger
	Bus      *events.Bus
	Queue    *jobs.Queue
	Auth     *authservice.Service
	Admin    *adminservice.Service
	Project  *projectservice.Service
	Document *documentservice.Service
	Entity   *entityservice.Service
	Plot     *plotservice.Service
	Review   *reviewservice.Service
	AI       *aiservice.Service
	// StreamContext bounds long-lived streaming handlers (SSE). It is canceled
	// during shutdown so those handlers unblock, while ordinary requests keep
	// the normal drain semantics. Nil disables the shutdown cancellation.
	StreamContext context.Context
}

// Server owns the Gin engine and all HTTP handlers.
type Server struct {
	engine    *gin.Engine
	log       *logger.Logger
	streamCtx context.Context

	auth     *authhandler.Handler
	admin    *adminhandler.Handler
	project  *projecthandler.Handler
	document *documenthandler.Handler
	entity   *entityhandler.Handler
	ai       *aihandler.Handler
	system   *systemhandler.Handler
}

const (
	// maxRequestBytes bounds JSON bodies (a 30k-character chapter fits easily).
	maxRequestBytes = 8 << 20
	uploadMaxBytes  = 6 << 20
)

// New builds a Gin-backed server with all routes registered.
func New(deps Deps) *Server {
	if os.Getenv("GIN_MODE") == "" {
		gin.SetMode(gin.ReleaseMode)
	}
	engine := gin.New()
	var proxies []string
	if len(deps.Config.TrustedProxies) > 0 {
		proxies = deps.Config.TrustedProxies
	}
	if err := engine.SetTrustedProxies(proxies); err != nil && deps.Logger != nil {
		deps.Logger.Error("server: invalid trusted proxies", "error", err)
	}
	engine.Use(
		middleware.Logging(deps.Logger),
		gin.Recovery(),
		middleware.RequireClientHeader(),
		middleware.ResolveUser(deps.Auth, deps.Logger),
	)
	streamCtx := deps.StreamContext
	if streamCtx == nil {
		streamCtx = context.Background()
	}
	s := &Server{
		engine: engine, log: deps.Logger, streamCtx: streamCtx,
		auth:     authhandler.New(deps.Auth, deps.Config, deps.Logger),
		admin:    adminhandler.New(deps.Admin, deps.Auth, deps.Logger),
		project:  projecthandler.New(deps.Project, deps.Document, deps.Entity, deps.Plot, deps.AI, deps.Bus, deps.Logger),
		document: documenthandler.New(deps.Document, deps.Review, deps.Plot, deps.Project, deps.AI, deps.Logger),
		entity:   entityhandler.New(deps.Entity, deps.Logger),
		ai:       aihandler.New(deps.AI, deps.Queue, deps.Pool, deps.Logger),
		system:   systemhandler.New(deps.Pinger, deps.Pool, deps.Config, deps.Logger),
	}
	s.routes()
	engine.NoRoute(s.system.NoRoute)
	return s
}

// Handler returns the Gin engine as an http.Handler.
func (s *Server) Handler() http.Handler { return s.engine }
