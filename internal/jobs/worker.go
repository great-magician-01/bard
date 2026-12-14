package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/events"
	"github.com/great-magician-01/bard/internal/logger"
)

// Handler runs one job and returns its result, token usage, model profile,
// prompt version and error.
type Handler func(ctx context.Context, job entity.AIJob) (result any, tokensIn, tokensOut int, profileID *uuid.UUID, promptVersion string, err error)

type retryableError interface{ Retryable() bool }

// Worker polls the queue and executes jobs sequentially.
type Worker struct {
	queue   *Queue
	id      string
	handler Handler
	bus     *events.Bus
	log     *logger.Logger
}

// NewWorker builds a named worker.
func NewWorker(queue *Queue, id string, handler Handler, bus *events.Bus, log *logger.Logger) *Worker {
	return &Worker{queue: queue, id: id, handler: handler, bus: bus, log: log}
}

func (w *Worker) publish(job *entity.AIJob) {
	if w.bus == nil || job == nil || job.ProjectID == nil {
		return
	}
	ev := events.Event{Type: "job.updated", JobID: job.ID.String(), Kind: job.Kind, Status: job.Status}
	if job.DocumentID != nil {
		ev.DocumentID = job.DocumentID.String()
	}
	w.bus.Publish(job.ProjectID.String(), ev)
}

// Run blocks until ctx is canceled, processing due jobs one at a time.
func (w *Worker) Run(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		job, err := w.queue.Claim(ctx, w.id)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			w.log.Error("jobs: claim failed", "error", err)
			if !sleepCtx(ctx, 2*time.Second) {
				return
			}
			continue
		}
		if job == nil {
			if !sleepCtx(ctx, 400*time.Millisecond) {
				return
			}
			continue
		}
		w.publish(job)
		result, tin, tout, profileID, version, runErr := w.safeRun(ctx, job)
		bg, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if runErr == nil {
			updated, err := w.queue.Complete(bg, job.ID, result, tin, tout, profileID, version)
			if err != nil {
				w.log.Error("jobs: complete failed", "error", err, "job_id", job.ID.String())
			} else {
				w.publish(updated)
			}
			cancel()
			continue
		}
		if ctx.Err() != nil {
			_ = w.queue.Release(bg, job.ID)
			cancel()
			return
		}
		retryable := false
		var re retryableError
		if errors.As(runErr, &re) {
			retryable = re.Retryable()
		}
		updated, err := w.queue.Fail(bg, *job, runErr.Error(), retryable, tin, tout, profileID, version)
		if err != nil {
			w.log.Error("jobs: fail update failed", "error", err, "job_id", job.ID.String())
		} else {
			w.publish(updated)
		}
		w.log.Warn("job failed", "job_id", job.ID.String(), "kind", job.Kind, "retryable", retryable, "attempts", job.Attempts, "error", runErr.Error())
		cancel()
	}
}

func (w *Worker) safeRun(ctx context.Context, job *entity.AIJob) (result any, tin, tout int, profileID *uuid.UUID, version string, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = errors.New("job panicked")
			w.log.Error("jobs: panic recovered", "job_id", job.ID.String())
		}
	}()
	return w.handler(ctx, *job)
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
