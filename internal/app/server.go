// Package app assembles and runs the application.
package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/great-magician-01/bard/internal/ai"
	"github.com/great-magician-01/bard/internal/api"
	"github.com/great-magician-01/bard/internal/config"
	"github.com/great-magician-01/bard/internal/db"
	"github.com/great-magician-01/bard/internal/events"
	"github.com/great-magician-01/bard/internal/jobs"
	"github.com/great-magician-01/bard/internal/logger"
	"github.com/great-magician-01/bard/internal/service/admin"
	"github.com/great-magician-01/bard/internal/service/auth"
	"github.com/great-magician-01/bard/internal/service/document"
	"github.com/great-magician-01/bard/internal/service/entity"
	"github.com/great-magician-01/bard/internal/service/plot"
	"github.com/great-magician-01/bard/internal/service/project"
	"github.com/great-magician-01/bard/internal/service/review"
)

// Run initializes the application and serves until a shutdown signal arrives.
func Run() (retErr error) {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	time.Local = cfg.Location

	log, err := logger.New(cfg.LogDir, cfg.LogLevel)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := log.Close(); retErr == nil && cerr != nil {
			retErr = cerr
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	startupCtx, cancelStartup := context.WithTimeout(ctx, 60*time.Second)
	defer cancelStartup()

	database, err := db.Open(startupCtx, cfg)
	if err != nil {
		return err
	}
	defer database.Close()
	pool := database.Pool()

	if err := os.MkdirAll(cfg.UploadDir, 0o755); err != nil {
		return fmt.Errorf("app: create upload dir: %w", err)
	}

	bus := events.NewBus()
	queue := jobs.NewQueue(pool, cfg.AIDebounce, cfg.AIMaxAttempts)
	authStore := auth.NewStore(pool)
	authSvc := auth.New(authStore, cfg.SessionTTL)
	adminSvc := admin.New(pool, cfg.AppSecret)
	projectSvc := project.New(pool, cfg.Location)
	reviewSvc := review.New(pool, log)
	entitySvc := entity.New(pool, bus, log)
	plotSvc := plot.New(pool, reviewSvc, log)
	aiSvc := ai.New(pool, queue, bus, reviewSvc, ai.NewOpenAIClient(), cfg.AppSecret, cfg.AITimeout, log)
	docSvc := document.New(pool, cfg.Location, queue, bus, log)

	counts, err := database.Counts(startupCtx)
	if err != nil {
		return err
	}

	deps := api.Deps{
		Config: cfg, Logger: log, Pool: pool, Pinger: database, Bus: bus, Queue: queue,
		Auth: authSvc, Admin: adminSvc, Project: projectSvc, Document: docSvc,
		Entity: entitySvc, Plot: plotSvc, Review: reviewSvc, AI: aiSvc,
	}
	httpServer := &http.Server{
		Handler:           api.New(deps).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// SSE streams stay open; write deadlines are not imposed server-wide.
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
	}
	addr := net.JoinHostPort(cfg.Host, cfg.Port)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	if err := ensureInitialAdmin(startupCtx, authSvc, os.Stdout); err != nil {
		listener.Close()
		return err
	}

	workCtx, stopWorkers := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for i := 0; i < cfg.AIWorkers; i++ {
		worker := jobs.NewWorker(queue, fmt.Sprintf("bard-worker-%d-%d", os.Getpid(), i+1), aiSvc.RunJob, bus, log)
		wg.Add(1)
		go func() {
			defer wg.Done()
			worker.Run(workCtx)
		}()
	}
	go runSessionJanitor(workCtx, pool, log)

	log.Info("bard api listening",
		"addr", addr, "env", cfg.Env, "schema", cfg.DB.Schema,
		"users", counts.Users, "projects", counts.Projects, "documents", counts.Documents,
		"workers", cfg.AIWorkers,
	)

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- httpServer.Serve(listener)
	}()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			retErr = err
		}
	case <-ctx.Done():
	}

	stopWorkers()
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelShutdown()
	if err := httpServer.Shutdown(shutdownCtx); err != nil && retErr == nil {
		retErr = err
	}
	wg.Wait()
	return retErr
}
