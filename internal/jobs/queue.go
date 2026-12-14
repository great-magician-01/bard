// Package jobs implements the PostgreSQL-backed AI task queue.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/great-magician-01/bard/internal/entity"
)

// Queue stores and polls ai_jobs rows.
type Queue struct {
	pool        *pgxpool.Pool
	debounce    time.Duration
	maxAttempts int
}

// NewQueue builds a queue. debounce delays extraction jobs by default.
func NewQueue(pool *pgxpool.Pool, debounce time.Duration, maxAttempts int) *Queue {
	if maxAttempts < 1 {
		maxAttempts = 3
	}
	return &Queue{pool: pool, debounce: debounce, maxAttempts: maxAttempts}
}

// EnqueueParams describes a job to insert or merge.
type EnqueueParams struct {
	ProjectID   *uuid.UUID
	DocumentID  *uuid.UUID
	Kind        string
	DedupeKey   string
	Payload     any
	RequestedBy *uuid.UUID
	RunAfter    *time.Time
	MaxAttempts int
}

const jobColumns = `id, project_id, document_id, kind, dedupe_key, payload, status, attempts, max_attempts,
	run_after, locked_by, started_at, finished_at, result, error, tokens_in, tokens_out,
	model_profile_id, prompt_version, requested_by, created_at, updated_at`

func qualifiedJobColumns(alias string) string {
	cols := strings.Split(jobColumns, ",")
	for i, c := range cols {
		cols[i] = alias + "." + strings.TrimSpace(c)
	}
	return strings.Join(cols, ", ")
}

type rowScanner interface{ Scan(dest ...any) error }

func scanJob(row rowScanner) (*entity.AIJob, error) {
	var j entity.AIJob
	err := row.Scan(&j.ID, &j.ProjectID, &j.DocumentID, &j.Kind, &j.DedupeKey, &j.Payload, &j.Status,
		&j.Attempts, &j.MaxAttempts, &j.RunAfter, &j.LockedBy, &j.StartedAt, &j.FinishedAt, &j.Result,
		&j.Error, &j.TokensIn, &j.TokensOut, &j.ModelProfileID, &j.PromptVersion, &j.RequestedBy,
		&j.CreatedAt, &j.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

func encodePayload(p any) []byte {
	if p == nil {
		return []byte("{}")
	}
	switch v := p.(type) {
	case json.RawMessage:
		if len(v) == 0 {
			return []byte("{}")
		}
		return v
	case []byte:
		return v
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return []byte("{}")
		}
		return b
	}
}

// Enqueue inserts a job, merging into an existing queued job with the same
// non-empty dedupe key by delaying run_after and replacing the payload.
func (q *Queue) Enqueue(ctx context.Context, p EnqueueParams) (*entity.AIJob, error) {
	payload := encodePayload(p.Payload)
	runAfter := time.Now()
	if p.RunAfter != nil {
		runAfter = *p.RunAfter
	}
	maxAttempts := p.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = q.maxAttempts
	}
	if p.DedupeKey != "" {
		row := q.pool.QueryRow(ctx, `INSERT INTO ai_jobs
			(project_id, document_id, kind, dedupe_key, payload, status, max_attempts, run_after, requested_by)
			VALUES ($1, $2, $3, $4, $5, 'queued', $6, $7, $8)
			ON CONFLICT (dedupe_key) WHERE status = 'queued' AND dedupe_key <> ''
			DO UPDATE SET payload = EXCLUDED.payload, run_after = EXCLUDED.run_after,
				document_id = COALESCE(EXCLUDED.document_id, ai_jobs.document_id),
				requested_by = COALESCE(EXCLUDED.requested_by, ai_jobs.requested_by),
				max_attempts = EXCLUDED.max_attempts, updated_at = now()
			RETURNING `+jobColumns,
			p.ProjectID, p.DocumentID, p.Kind, p.DedupeKey, payload, maxAttempts, runAfter, p.RequestedBy)
		return scanJob(row)
	}
	row := q.pool.QueryRow(ctx, `INSERT INTO ai_jobs
		(project_id, document_id, kind, dedupe_key, payload, status, max_attempts, run_after, requested_by)
		VALUES ($1, $2, $3, '', $4, 'queued', $5, $6, $7)
		RETURNING `+jobColumns,
		p.ProjectID, p.DocumentID, p.Kind, payload, maxAttempts, runAfter, p.RequestedBy)
	return scanJob(row)
}

// EnqueueExtract queues (or debounces) extraction for one document.
func (q *Queue) EnqueueExtract(ctx context.Context, projectID, documentID uuid.UUID, requestedBy *uuid.UUID, delay bool) (*entity.AIJob, error) {
	runAfter := time.Now()
	if delay && q.debounce > 0 {
		runAfter = runAfter.Add(q.debounce)
	}
	return q.Enqueue(ctx, EnqueueParams{
		ProjectID:   &projectID,
		DocumentID:  &documentID,
		Kind:        entity.JobExtract,
		DedupeKey:   "extract:" + documentID.String(),
		Payload:     map[string]any{"document_id": documentID.String()},
		RequestedBy: requestedBy,
		RunAfter:    &runAfter,
	})
}

// Claim atomically locks the next due queued job for a worker.
func (q *Queue) Claim(ctx context.Context, workerID string) (*entity.AIJob, error) {
	row := q.pool.QueryRow(ctx, `WITH next AS (
			SELECT id FROM ai_jobs
			WHERE status = 'queued' AND run_after <= now()
			ORDER BY run_after ASC, created_at ASC
			FOR UPDATE SKIP LOCKED LIMIT 1
		)
		UPDATE ai_jobs j SET status = 'running', locked_by = $1, started_at = now(),
			attempts = attempts + 1, updated_at = now()
		FROM next WHERE j.id = next.id
		RETURNING `+qualifiedJobColumns("j"), workerID)
	job, err := scanJob(row)
	if errors.Is(err, entity.ErrNotFound) {
		return nil, nil
	}
	return job, err
}

// Complete marks a running job succeeded.
func (q *Queue) Complete(ctx context.Context, id uuid.UUID, result any, tokensIn, tokensOut int, profileID *uuid.UUID, promptVersion string) (*entity.AIJob, error) {
	var resultJSON any
	if result != nil {
		resultJSON = encodePayload(result)
	}
	row := q.pool.QueryRow(ctx, `UPDATE ai_jobs SET status = 'succeeded', result = $2, error = NULL,
			tokens_in = $3, tokens_out = $4, model_profile_id = $5, prompt_version = $6,
			finished_at = now(), updated_at = now()
		WHERE id = $1 RETURNING `+jobColumns, id, resultJSON, tokensIn, tokensOut, profileID, promptVersion)
	return scanJob(row)
}

// Fail records a job failure. Retryable failures below the attempt limit are
// re-queued with exponential backoff; everything else becomes failed.
func (q *Queue) Fail(ctx context.Context, job entity.AIJob, message string, retryable bool, tokensIn, tokensOut int, profileID *uuid.UUID, promptVersion string) (*entity.AIJob, error) {
	if retryable && job.Attempts < job.MaxAttempts {
		delaySeconds := 15 * job.Attempts
		row := q.pool.QueryRow(ctx, `UPDATE ai_jobs SET status = 'queued', run_after = now() + make_interval(secs => $2),
				locked_by = NULL, started_at = NULL, error = $3, tokens_in = $4, tokens_out = $5,
				model_profile_id = $6, prompt_version = $7, updated_at = now()
			WHERE id = $1 RETURNING `+jobColumns, job.ID, delaySeconds, message, tokensIn, tokensOut, profileID, promptVersion)
		return scanJob(row)
	}
	row := q.pool.QueryRow(ctx, `UPDATE ai_jobs SET status = 'failed', error = $2, finished_at = now(),
			tokens_in = $3, tokens_out = $4, model_profile_id = $5, prompt_version = $6, updated_at = now()
		WHERE id = $1 RETURNING `+jobColumns, job.ID, message, tokensIn, tokensOut, profileID, promptVersion)
	return scanJob(row)
}

// Release returns a running job to the queue (used on graceful shutdown).
func (q *Queue) Release(ctx context.Context, id uuid.UUID) error {
	_, err := q.pool.Exec(ctx, `UPDATE ai_jobs SET status = 'queued', locked_by = NULL, started_at = NULL,
			attempts = GREATEST(attempts - 1, 0), updated_at = now()
		WHERE id = $1 AND status = 'running'`, id)
	return err
}

// Recovery reports how many rows a startup recovery requeued.
type Recovery struct {
	Jobs      int64
	Documents int64
}

// RecoverRunning requeues jobs left 'running' by a previous process (crash,
// OOM kill or container restart) and re-opens the analysis state of documents
// whose extraction was interrupted. The attempt counter is intentionally NOT
// rolled back: a job that repeatedly crashes the process must still exhaust its
// retry budget instead of looping forever. Graceful shutdown does not come
// through here - it uses Release, which refunds the interrupted attempt.
func (q *Queue) RecoverRunning(ctx context.Context) (Recovery, error) {
	var out Recovery
	tag, err := q.pool.Exec(ctx, `UPDATE ai_jobs SET status = 'queued', locked_by = NULL, started_at = NULL,
			updated_at = now()
		WHERE status = 'running'`)
	if err != nil {
		return out, err
	}
	out.Jobs = tag.RowsAffected()
	tag, err = q.pool.Exec(ctx, `UPDATE documents SET analysis_state = 'queued', updated_at = now()
		WHERE analysis_state = 'running' AND deleted_at IS NULL
		  AND EXISTS (SELECT 1 FROM ai_jobs j
			WHERE j.document_id = documents.id AND j.kind = 'extract' AND j.status = 'queued')`)
	if err != nil {
		return out, err
	}
	out.Documents = tag.RowsAffected()
	return out, nil
}

// Get returns one job.
func (q *Queue) Get(ctx context.Context, id uuid.UUID) (*entity.AIJob, error) {
	row := q.pool.QueryRow(ctx, `SELECT `+jobColumns+` FROM ai_jobs WHERE id = $1`, id)
	return scanJob(row)
}

// Cancel cancels a queued job. Running jobs cannot be canceled.
func (q *Queue) Cancel(ctx context.Context, id uuid.UUID) (*entity.AIJob, error) {
	row := q.pool.QueryRow(ctx, `UPDATE ai_jobs SET status = 'canceled', finished_at = now(), updated_at = now()
		WHERE id = $1 AND status = 'queued' RETURNING `+jobColumns, id)
	job, err := scanJob(row)
	if err == nil {
		return job, nil
	}
	if !errors.Is(err, entity.ErrNotFound) {
		return nil, err
	}
	existing, getErr := q.Get(ctx, id)
	if getErr != nil {
		return nil, getErr
	}
	if existing.Status == entity.JobRunning {
		return nil, entity.Conflict("job_running", "任务正在运行，无法取消")
	}
	return nil, entity.BadRequest("invalid_state", "任务已结束，无法取消")
}

// CountRunningForProfile reports how many running jobs target a profile.
func (q *Queue) CountRunningForProfile(ctx context.Context, profileID uuid.UUID) (int, error) {
	var n int
	err := q.pool.QueryRow(ctx, `SELECT count(*) FROM ai_jobs WHERE status = 'running' AND model_profile_id = $1`, profileID).Scan(&n)
	return n, err
}

// Pool exposes the pool for handlers that need read-only job queries.
func (q *Queue) Pool() *pgxpool.Pool { return q.pool }
