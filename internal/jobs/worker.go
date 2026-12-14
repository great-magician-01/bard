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

const (
	// persistAttempts bounds how often a queue state transition is retried.
	persistAttempts = 3
	// persistTimeout bounds one persistence attempt.
	persistTimeout = 5 * time.Second
)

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
		// The shutdown check comes first: during drain the worker must never
		// write 'succeeded', even when the handler already returned a result.
		switch finishOutcomeFor(ctx.Err(), runErr) {
		case finishRelease:
			w.release(job.ID)
			return
		case finishComplete:
			w.completeJob(job, result, tin, tout, profileID, version)
			continue
		}
		retryable := RetryableError(runErr)
		var updated *entity.AIJob
		err = w.persist("fail", job.ID, func(bg context.Context) error {
			var ferr error
			updated, ferr = w.queue.Fail(bg, *job, runErr.Error(), retryable, tin, tout, profileID, version)
			return ferr
		})
		if err != nil {
			w.log.Error("jobs: fail update failed, releasing job", "error", err, "job_id", job.ID.String())
			w.release(job.ID)
		} else {
			w.publish(updated)
		}
		w.log.Warn("job failed", "job_id", job.ID.String(), "kind", job.Kind, "retryable", retryable, "attempts", job.Attempts, "error", runErr.Error())
	}
}

// finishOutcome is how the worker persists one finished job.
type finishOutcome int

const (
	finishComplete finishOutcome = iota
	finishFail
	finishRelease
)

// finishOutcomeFor decides the persistence step for a finished job. A canceled
// worker context means shutdown, and shutdown never Completes: the job is
// released so the next start re-runs it deterministically.
func finishOutcomeFor(ctxErr, runErr error) finishOutcome {
	if ctxErr != nil {
		return finishRelease
	}
	if runErr == nil {
		return finishComplete
	}
	return finishFail
}

// RetryableError classifies an error for the queue. Errors that declare
// Retryable() keep their own verdict; a bare context cancellation or deadline
// error is retryable, matching extractFailureState so a job whose model call
// timed out is requeued instead of failing permanently.
func RetryableError(err error) bool {
	if err == nil {
		return false
	}
	var re retryableError
	if errors.As(err, &re) && re.Retryable() {
		return true
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// completeJob marks a job succeeded, releasing it when the write keeps failing.
func (w *Worker) completeJob(job *entity.AIJob, result any, tin, tout int, profileID *uuid.UUID, version string) {
	var updated *entity.AIJob
	err := w.persist("complete", job.ID, func(bg context.Context) error {
		var cerr error
		updated, cerr = w.queue.Complete(bg, job.ID, result, tin, tout, profileID, version)
		return cerr
	})
	if err != nil {
		// Never leave the row 'running': release it so a later claim re-runs
		// the job instead of leaving it stuck.
		w.log.Error("jobs: complete failed, releasing job", "error", err, "job_id", job.ID.String())
		w.release(job.ID)
		return
	}
	w.publish(updated)
}

// persist retries one queue state transition. A transient database error during
// Complete/Fail must not leave the job stuck in 'running', so callers release
// the job when every attempt fails.
func (w *Worker) persist(what string, jobID uuid.UUID, fn func(context.Context) error) error {
	delay := 200 * time.Millisecond
	var err error
	for attempt := 1; attempt <= persistAttempts; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), persistTimeout)
		err = fn(ctx)
		cancel()
		if err == nil {
			return nil
		}
		if w.log != nil {
			w.log.Warn("jobs: "+what+" update failed", "error", err, "job_id", jobID.String(), "attempt", attempt)
		}
		if attempt < persistAttempts {
			time.Sleep(delay)
			delay *= 2
		}
	}
	return err
}

// release returns a running job to the queue, retrying the update.
func (w *Worker) release(jobID uuid.UUID) {
	if err := w.persist("release", jobID, func(bg context.Context) error {
		return w.queue.Release(bg, jobID)
	}); err != nil {
		w.log.Error("jobs: release failed, job stays running until restart recovery", "error", err, "job_id", jobID.String())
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
