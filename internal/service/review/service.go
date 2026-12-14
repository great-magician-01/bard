// Package review owns review findings: fingerprint lifecycle, rule checks that
// operate on one document and finding status updates.
package review

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/logger"
	"github.com/great-magician-01/bard/internal/service/numeric"
)

// Service manages persisted findings.
type Service struct {
	pool *pgxpool.Pool
	log  *logger.Logger
}

// New builds the review service.
func New(pool *pgxpool.Pool, log *logger.Logger) *Service {
	return &Service{pool: pool, log: log}
}

// Fingerprint is the stable identity of a finding inside a document.
func Fingerprint(docID uuid.UUID, category, blockID, title string) string {
	sum := sha256.Sum256([]byte(docID.String() + "|" + category + "|" + blockID + "|" + title))
	return hex.EncodeToString(sum[:])
}

// ReplaceFindings upserts candidates for one source and category set, keeping
// user handling status, and marks open findings that disappeared as stale.
func (s *Service) ReplaceFindings(ctx context.Context, projectID, documentID uuid.UUID, source string, categories []string, baseRev int, candidates []entity.FindingCandidate, jobID *uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := s.ReplaceFindingsTx(ctx, tx, projectID, documentID, source, categories, baseRev, candidates, jobID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ReplaceFindingsTx is ReplaceFindings on a caller-owned transaction, so a
// project-wide revalidation commits every document as one unit.
func (s *Service) ReplaceFindingsTx(ctx context.Context, tx pgx.Tx, projectID, documentID uuid.UUID, source string, categories []string, baseRev int, candidates []entity.FindingCandidate, jobID *uuid.UUID) error {
	fingerprints := make([]string, 0, len(candidates))
	for _, c := range candidates {
		fp := Fingerprint(documentID, c.Category, c.BlockID, c.Title)
		fingerprints = append(fingerprints, fp)
		evidence := entity.FindingEvidenceJSON(c.Evidence)
		if _, err := tx.Exec(ctx, `INSERT INTO ai_findings
			(project_id, document_id, base_rev, source, category, severity, block_id, quote, title, message, evidence, suggestion, fingerprint, status, job_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, 'open', $14)
			ON CONFLICT (document_id, fingerprint) DO UPDATE SET
				base_rev = EXCLUDED.base_rev, source = EXCLUDED.source, category = EXCLUDED.category,
				severity = EXCLUDED.severity, block_id = EXCLUDED.block_id, quote = EXCLUDED.quote,
				message = EXCLUDED.message, evidence = EXCLUDED.evidence, suggestion = EXCLUDED.suggestion,
				job_id = COALESCE(EXCLUDED.job_id, ai_findings.job_id), updated_at = now(),
				status = CASE WHEN ai_findings.status = 'stale' THEN 'open' ELSE ai_findings.status END`,
			projectID, documentID, baseRev, source, c.Category, c.Severity, c.BlockID, c.Quote, c.Title, c.Message,
			evidence, c.Suggestion, fp, jobID); err != nil {
			return err
		}
	}
	if len(categories) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE ai_findings SET status = 'stale', updated_at = now()
			WHERE document_id = $1 AND source = $2 AND category = ANY($3) AND status = 'open'
			AND NOT (fingerprint = ANY($4))`, documentID, source, categories, fingerprints); err != nil {
			return err
		}
	}
	return nil
}

// RefreshNumericDocument validates one numeric document and stores its findings.
func (s *Service) RefreshNumericDocument(ctx context.Context, projectID, documentID uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := s.RefreshNumericDocumentTx(ctx, tx, projectID, documentID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RefreshNumericDocumentTx validates one numeric document inside the caller's
// transaction.
func (s *Service) RefreshNumericDocumentTx(ctx context.Context, tx pgx.Tx, projectID, documentID uuid.UUID) error {
	var content []byte
	var rev int
	var kind string
	err := tx.QueryRow(ctx, `SELECT content, current_rev, kind FROM documents
		WHERE id = $1 AND project_id = $2 AND deleted_at IS NULL`, documentID, projectID).Scan(&content, &rev, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if kind != entity.DocNumeric {
		return nil
	}
	candidates := numeric.ValidateTables(numeric.ParseTables(json.RawMessage(content)))
	return s.ReplaceFindingsTx(ctx, tx, projectID, documentID, entity.FindingSourceRule, []string{"numeric"}, rev, candidates, nil)
}

// RefreshNumericProject validates every numeric document in a project.
func (s *Service) RefreshNumericProject(ctx context.Context, projectID uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := s.RefreshNumericProjectTx(ctx, tx, projectID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RefreshNumericProjectTx validates every numeric document inside the caller's
// transaction.
func (s *Service) RefreshNumericProjectTx(ctx context.Context, tx pgx.Tx, projectID uuid.UUID) error {
	rows, err := tx.Query(ctx, `SELECT id FROM documents WHERE project_id = $1 AND kind = 'numeric' AND deleted_at IS NULL`, projectID)
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.RefreshNumericDocumentTx(ctx, tx, projectID, id); err != nil {
			return err
		}
	}
	return nil
}

const findingColumns = `f.id, f.project_id, f.document_id, f.base_rev, f.source, f.category, f.severity, f.block_id,
	f.quote, f.title, f.message, f.evidence, f.suggestion, f.fingerprint, f.status, f.status_note,
	f.handled_by, f.handled_at, f.job_id, f.created_at, f.updated_at`

type rowScanner interface{ Scan(dest ...any) error }

func scanFinding(row rowScanner) (*entity.Finding, error) {
	var f entity.Finding
	var evidence []byte
	err := row.Scan(&f.ID, &f.ProjectID, &f.DocumentID, &f.BaseRev, &f.Source, &f.Category, &f.Severity, &f.BlockID,
		&f.Quote, &f.Title, &f.Message, &evidence, &f.Suggestion, &f.Fingerprint, &f.Status, &f.StatusNote,
		&f.HandledBy, &f.HandledAt, &f.JobID, &f.CreatedAt, &f.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	f.Evidence = []entity.FindingEvidence{}
	if len(evidence) > 0 {
		_ = json.Unmarshal(evidence, &f.Evidence)
	}
	return &f, nil
}

func validFindingStatus(status string, allowStale bool) bool {
	switch status {
	case entity.FindingOpen, entity.FindingAccepted, entity.FindingDismissed, entity.FindingResolved:
		return true
	case entity.FindingStale:
		return allowStale
	}
	return false
}

// ListFindings returns findings of one owned document.
func (s *Service) ListFindings(ctx context.Context, ownerID, docID uuid.UUID, status string) ([]entity.Finding, error) {
	var owned bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM documents d JOIN projects p ON p.id = d.project_id
		WHERE d.id = $1 AND p.owner_id = $2 AND p.deleted_at IS NULL)`, docID, ownerID).Scan(&owned); err != nil {
		return nil, err
	}
	if !owned {
		return nil, entity.ErrNotFound
	}
	query := `SELECT ` + findingColumns + ` FROM ai_findings f WHERE f.document_id = $1`
	args := []any{docID}
	if status != "" {
		if !validFindingStatus(status, true) {
			return nil, entity.BadRequest("invalid_request", "无效的审稿状态筛选")
		}
		args = append(args, status)
		query += ` AND f.status = $2`
	}
	query += ` ORDER BY CASE f.severity WHEN 'error' THEN 0 WHEN 'warn' THEN 1 ELSE 2 END, f.created_at DESC`
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []entity.Finding{}
	for rows.Next() {
		f, err := scanFinding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, rows.Err()
}

// UpdateFinding lets the owner accept, dismiss, resolve or reopen a finding.
func (s *Service) UpdateFinding(ctx context.Context, ownerID, findingID uuid.UUID, status, note string, userID uuid.UUID) (*entity.Finding, error) {
	if status == entity.FindingStale || !validFindingStatus(status, false) {
		return nil, entity.BadRequest("invalid_request", "无效的处理状态")
	}
	if len([]rune(note)) > 500 {
		return nil, entity.BadRequest("invalid_request", "备注不超过 500 字")
	}
	row := s.pool.QueryRow(ctx, `UPDATE ai_findings f SET status = $2, status_note = $3, handled_by = $4,
			handled_at = now(), updated_at = now()
		FROM documents d JOIN projects p ON p.id = d.project_id
		WHERE f.id = $1 AND f.document_id = d.id AND p.owner_id = $5
		RETURNING `+findingColumns, findingID, status, note, userID, ownerID)
	f, err := scanFinding(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, entity.ErrNotFound
	}
	return f, err
}
