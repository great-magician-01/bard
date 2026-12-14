package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	aiservice "github.com/great-magician-01/bard/internal/ai"
	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/jobs"
	"github.com/great-magician-01/bard/internal/migrations"
	documentservice "github.com/great-magician-01/bard/internal/service/document"
	entityservice "github.com/great-magician-01/bard/internal/service/entity"
	plotservice "github.com/great-magician-01/bard/internal/service/plot"
	projectservice "github.com/great-magician-01/bard/internal/service/project"
	reviewservice "github.com/great-magician-01/bard/internal/service/review"
)

var schemaName = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

type extractProvider struct{}

func (extractProvider) Chat(_ context.Context, req aiservice.ChatRequest) (*aiservice.ChatResult, error) {
	if len(req.Tools) != 1 || req.Tools[0].Function.Name != "extract" {
		return nil, fmt.Errorf("unexpected extract tools: %+v", req.Tools)
	}
	return &aiservice.ChatResult{
		ToolCalls: []aiservice.ToolCall{{
			ID: "call_1", Type: "function",
			Function: aiservice.ToolCallFunction{
				Name:      "extract",
				Arguments: `{"entities":[],"mentions":[],"facts":[],"relations":[],"foreshadowing":{"setups":[],"payoffs":[]}}`,
			},
		}},
		Usage: aiservice.Usage{TokensIn: 5, TokensOut: 7},
	}, nil
}

func (p extractProvider) ChatStream(ctx context.Context, req aiservice.ChatRequest, _ func(string) error) (*aiservice.ChatResult, error) {
	return p.Chat(ctx, req)
}

func TestPostgresDocumentIntegrity(t *testing.T) {
	dsn := os.Getenv("BARD_TEST_PG_DSN")
	schema := os.Getenv("BARD_TEST_PG_SCHEMA")
	if dsn == "" || schema == "" {
		t.Skip("set BARD_TEST_PG_DSN and BARD_TEST_PG_SCHEMA to run PostgreSQL integration tests")
	}
	if !schemaName.MatchString(schema) {
		t.Fatal("invalid test schema name")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	poolCfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}

	sqlDB := stdlib.OpenDB(*poolCfg.ConnConfig)
	defer sqlDB.Close()
	goose.SetLogger(goose.NopLogger())
	goose.SetTableName("bard_migrations")
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpToContext(ctx, sqlDB, ".", 4); err != nil {
		t.Fatalf("migrate to pre-integrity version: %v", err)
	}

	// Recreate the legacy state: two independently parented branches share both
	// their root paths and their child paths.
	seed := `
	INSERT INTO users (id, username, password_hash, role, status) VALUES
		('00000000-0000-0000-0000-000000000001', 'integration', 'unused', 'admin', 'active');
	INSERT INTO projects (id, owner_id, name, kind) VALUES
		('00000000-0000-0000-0000-000000000002', '00000000-0000-0000-0000-000000000001', 'legacy', 'novel');
	INSERT INTO documents (id, project_id, parent_id, kind, title, sort_key, path) VALUES
		('00000000-0000-0000-0000-000000000003', '00000000-0000-0000-0000-000000000002', NULL, 'volume', 'legacy-a', 'V', '!V'),
		('00000000-0000-0000-0000-000000000004', '00000000-0000-0000-0000-000000000002', NULL, 'volume', 'legacy-b', 'V', '!V'),
		('00000000-0000-0000-0000-000000000005', '00000000-0000-0000-0000-000000000002', '00000000-0000-0000-0000-000000000003', 'chapter', 'legacy-a-child', 'V', '!V!V'),
		('00000000-0000-0000-0000-000000000006', '00000000-0000-0000-0000-000000000002', '00000000-0000-0000-0000-000000000004', 'chapter', 'legacy-b-child', 'V', '!V!V');`
	if _, err := pool.Exec(ctx, seed); err != nil {
		t.Fatalf("seed legacy duplicates: %v", err)
	}
	if err := goose.UpContext(ctx, sqlDB, "."); err != nil {
		t.Fatalf("apply integrity migration with legacy duplicates: %v", err)
	}
	var duplicates int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM (
		SELECT path FROM documents WHERE deleted_at IS NULL GROUP BY project_id, path HAVING count(*) > 1
	) AS dup`).Scan(&duplicates); err != nil {
		t.Fatal(err)
	}
	if duplicates != 0 {
		t.Fatalf("migration left %d duplicate live paths", duplicates)
	}
	var parentOK bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM documents c JOIN documents p ON p.id = c.parent_id
		WHERE c.title = 'legacy-b-child' AND p.title = 'legacy-b'
	)`).Scan(&parentOK); err != nil || !parentOK {
		t.Fatalf("migration changed parent links: ok=%v err=%v", parentOK, err)
	}

	// Exercise the original delete/create/restore collision sequence through the
	// real service. Restoring A must re-key A, and deleting A must not touch B.
	ownerID := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	projectID := uuid.MustParse("00000000-0000-0000-0000-000000000010")
	if _, err := pool.Exec(ctx, `INSERT INTO projects (id, owner_id, name, kind) VALUES ($1, $2, 'service', 'novel')`, projectID, ownerID); err != nil {
		t.Fatal(err)
	}
	docs := documentservice.New(pool, time.Local, nil, nil, nil)
	volumeA, err := docs.Create(ctx, ownerID, documentservice.CreateInput{ProjectID: projectID, Kind: entity.DocVolume, Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	chapterA, err := docs.Create(ctx, ownerID, documentservice.CreateInput{ProjectID: projectID, ParentID: &volumeA.ID, Kind: entity.DocChapter, Title: "A-child"})
	if err != nil {
		t.Fatal(err)
	}
	if err := docs.Delete(ctx, ownerID, volumeA.ID); err != nil {
		t.Fatal(err)
	}
	volumeB, err := docs.Create(ctx, ownerID, documentservice.CreateInput{ProjectID: projectID, Kind: entity.DocVolume, Title: "B"})
	if err != nil {
		t.Fatal(err)
	}
	chapterB, err := docs.Create(ctx, ownerID, documentservice.CreateInput{ProjectID: projectID, ParentID: &volumeB.ID, Kind: entity.DocChapter, Title: "B-child"})
	if err != nil {
		t.Fatal(err)
	}
	restoredA, err := docs.Untrash(ctx, ownerID, volumeA.ID)
	if err != nil {
		t.Fatalf("restore colliding subtree: %v", err)
	}
	if restoredA.Path == volumeB.Path || restoredA.SortKey == volumeB.SortKey {
		t.Fatalf("restored root still collides: A=%+v B=%+v", restoredA, volumeB)
	}
	if err := docs.Delete(ctx, ownerID, volumeA.ID); err != nil {
		t.Fatal(err)
	}
	var bLive bool
	if err := pool.QueryRow(ctx, `SELECT deleted_at IS NULL FROM documents WHERE id = $1`, chapterB.ID).Scan(&bLive); err != nil {
		t.Fatal(err)
	}
	if !bLive {
		t.Fatal("deleting restored A also deleted B's independently parented child")
	}
	var aChildDeleted bool
	if err := pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM documents WHERE id = $1`, chapterA.ID).Scan(&aChildDeleted); err != nil || !aChildDeleted {
		t.Fatalf("deleting A did not delete its own child: deleted=%v err=%v", aChildDeleted, err)
	}

	// Concurrent patches to one row must commute: meta-only writes cannot revert
	// a title, and independent keys must both survive.
	title := "renamed"
	first := make(chan error, 1)
	second := make(chan error, 1)
	go func() {
		_, err := docs.PatchMeta(ctx, ownerID, chapterB.ID, &title, json.RawMessage(`{"x":1}`))
		first <- err
	}()
	go func() {
		_, err := docs.PatchMeta(ctx, ownerID, chapterB.ID, nil, json.RawMessage(`{"summary":"new"}`))
		second <- err
	}()
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	updated, err := docs.Get(ctx, ownerID, chapterB.ID)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(updated.Meta, &meta); err != nil {
		t.Fatal(err)
	}
	if updated.Title != title || meta["x"] != float64(1) || meta["summary"] != "new" {
		t.Fatalf("concurrent meta update was lost: title=%q meta=%v", updated.Title, meta)
	}

	// Re-running extraction for the same revision (including revision zero) must
	// complete the state transition, and every actual execution must be metered.
	profileID := uuid.MustParse("00000000-0000-0000-0000-000000000020")
	if _, err := pool.Exec(ctx, `INSERT INTO model_profiles (id, name, base_url, model, capabilities)
		VALUES ($1, 'integration-model', 'http://localhost', 'fake', '{"max_context":32000,"max_output":4096,"concurrency":1}')`, profileID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO ai_bindings (purpose, profile_id) VALUES ('extract', $1)`, profileID); err != nil {
		t.Fatal(err)
	}
	aiSvc := aiservice.New(pool, nil, nil, reviewservice.New(pool, nil), extractProvider{}, make([]byte, 32), 5*time.Second, nil)
	jobID := uuid.MustParse("00000000-0000-0000-0000-000000000021")
	job := entity.AIJob{ID: jobID, ProjectID: &projectID, DocumentID: &chapterB.ID, Kind: entity.JobExtract,
		RequestedBy: &ownerID, Attempts: 1, MaxAttempts: 3}
	if _, err := pool.Exec(ctx, `INSERT INTO ai_jobs (id, project_id, document_id, kind, status, attempts, max_attempts)
		VALUES ($1, $2, $3, 'extract', 'running', 1, 3)`, jobID, projectID, chapterB.ID); err != nil {
		t.Fatal(err)
	}
	for run := 0; run < 2; run++ {
		_, tin, tout, _, _, err := aiSvc.RunJob(ctx, job)
		if err != nil {
			t.Fatalf("same-rev extraction %d: %v", run+1, err)
		}
		if tin != 5 || tout != 7 {
			t.Fatalf("unexpected usage for run %d: in=%d out=%d", run+1, tin, tout)
		}
		var state string
		var analyzedRev int
		if err := pool.QueryRow(ctx, `SELECT analysis_state, analyzed_rev FROM documents WHERE id = $1`, chapterB.ID).Scan(&state, &analyzedRev); err != nil {
			t.Fatal(err)
		}
		if state != entity.AnalysisIdle || analyzedRev != 0 {
			t.Fatalf("run %d left invalid analysis state: state=%q rev=%d", run+1, state, analyzedRev)
		}
	}
	var ledgerRows, totalIn, totalOut int
	if err := pool.QueryRow(ctx, `SELECT count(*), COALESCE(sum(tokens_in), 0), COALESCE(sum(tokens_out), 0)
		FROM usage_ledger WHERE job_id = $1 AND purpose = 'extract'`, jobID).Scan(&ledgerRows, &totalIn, &totalOut); err != nil {
		t.Fatal(err)
	}
	if ledgerRows != 2 || totalIn != 10 || totalOut != 14 {
		t.Fatalf("executions were not metered independently: rows=%d in=%d out=%d", ledgerRows, totalIn, totalOut)
	}

	// Entity merge must also move dialogue speaker references.
	entityA := uuid.MustParse("00000000-0000-0000-0000-000000000030")
	entityB := uuid.MustParse("00000000-0000-0000-0000-000000000031")
	if _, err := pool.Exec(ctx, `INSERT INTO entities (id, project_id, kind, name, source) VALUES
		($1, $3, 'character', 'speaker-a', 'user'), ($2, $3, 'character', 'speaker-b', 'user')`, entityA, entityB, projectID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO document_blocks (document_id, block_id, ord, type, text, speaker_entity_id, speaker_name)
		VALUES ($1, 'integration-dialogue', 0, 'dialogue', 'hello', $2, 'speaker-a')`, chapterB.ID, entityA); err != nil {
		t.Fatal(err)
	}
	if _, err := entityservice.New(pool, nil, nil).Merge(ctx, ownerID, entityA, entityB); err != nil {
		t.Fatal(err)
	}
	var mergedSpeaker uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT speaker_entity_id FROM document_blocks WHERE document_id = $1 AND block_id = 'integration-dialogue'`, chapterB.ID).Scan(&mergedSpeaker); err != nil {
		t.Fatal(err)
	}
	if mergedSpeaker != entityB {
		t.Fatalf("dialogue speaker was not migrated: %s", mergedSpeaker)
	}

	// Canceling a queued extraction must immediately clear the document state.
	queue := jobs.NewQueue(pool, 0, 3)
	aiWithQueue := aiservice.New(pool, queue, nil, reviewservice.New(pool, nil), extractProvider{}, make([]byte, 32), 5*time.Second, nil)
	if _, err := pool.Exec(ctx, `UPDATE documents SET analysis_state = 'queued' WHERE id = $1`, chapterB.ID); err != nil {
		t.Fatal(err)
	}
	queuedJob, err := queue.EnqueueExtract(ctx, projectID, chapterB.ID, &ownerID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := aiWithQueue.CancelJob(ctx, ownerID, queuedJob.ID); err != nil {
		t.Fatal(err)
	}
	var canceledStatus, idleState string
	if err := pool.QueryRow(ctx, `SELECT j.status, d.analysis_state FROM ai_jobs j JOIN documents d ON d.id = j.document_id WHERE j.id = $1`, queuedJob.ID).Scan(&canceledStatus, &idleState); err != nil {
		t.Fatal(err)
	}
	if canceledStatus != entity.JobCanceled || idleState != entity.AnalysisIdle {
		t.Fatalf("cancel did not converge state: job=%q document=%q", canceledStatus, idleState)
	}

	// Crash recovery requeues running work without consuming another attempt.
	recoveryJob, err := queue.EnqueueExtract(ctx, projectID, chapterB.ID, &ownerID, false)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := queue.Claim(ctx, "integration-worker")
	if err != nil || claimed == nil || claimed.ID != recoveryJob.ID {
		t.Fatalf("claim recovery job: job=%v err=%v", claimed, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE documents SET analysis_state = 'running' WHERE id = $1`, chapterB.ID); err != nil {
		t.Fatal(err)
	}
	recovery, err := queue.RecoverRunning(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if recovery.Jobs < 1 || recovery.Documents < 1 {
		t.Fatalf("nothing recovered: %+v", recovery)
	}
	var recoveredStatus, recoveredDocState string
	var recoveredAttempts int
	if err := pool.QueryRow(ctx, `SELECT j.status, j.attempts, d.analysis_state FROM ai_jobs j JOIN documents d ON d.id = j.document_id WHERE j.id = $1`, recoveryJob.ID).Scan(&recoveredStatus, &recoveredAttempts, &recoveredDocState); err != nil {
		t.Fatal(err)
	}
	if recoveredStatus != entity.JobQueued || recoveredAttempts != 1 || recoveredDocState != entity.AnalysisQueued {
		t.Fatalf("unexpected recovery state: status=%q attempts=%d document=%q", recoveredStatus, recoveredAttempts, recoveredDocState)
	}

	// Findings belonging to trashed documents must disappear from project cards.
	if _, err := pool.Exec(ctx, `INSERT INTO ai_findings (id, project_id, document_id, base_rev, source, category, severity, title, message, fingerprint)
		VALUES ('00000000-0000-0000-0000-000000000040', $1, $2, 0, 'rule', 'branch', 'warn', 'trashed', 'trashed', 'integration-finding')`, projectID, chapterB.ID); err != nil {
		t.Fatal(err)
	}
	if err := docs.Delete(ctx, ownerID, chapterB.ID); err != nil {
		t.Fatal(err)
	}
	projects, err := projectservice.New(pool, time.Local).List(ctx, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	foundProject := false
	for _, item := range projects {
		if item.ID == projectID {
			foundProject = true
			if item.Stats.OpenFindings != 0 || item.Stats.RuleFindings != 0 {
				t.Fatalf("trashed findings still counted: %+v", item.Stats)
			}
		}
	}
	if !foundProject {
		t.Fatal("integration project missing from project list")
	}

	// Six-step regression for restoring a subtree whose rows share sort keys.
	// 1. create V with child C1; 2. delete C1; 3. create C2 under V, which takes
	// over the freed key; 4. delete C2; 5. delete V; 6. restore V. The subtree
	// now holds two duplicate keys, and Untrash must repair them deterministically
	// instead of failing with a permanent conflict.
	dupProjectID := uuid.MustParse("00000000-0000-0000-0000-000000000011")
	if _, err := pool.Exec(ctx, `INSERT INTO projects (id, owner_id, name, kind) VALUES ($1, $2, 'untrash-duplicates', 'novel')`, dupProjectID, ownerID); err != nil {
		t.Fatal(err)
	}
	dupV, err := docs.Create(ctx, ownerID, documentservice.CreateInput{ProjectID: dupProjectID, Kind: entity.DocVolume, Title: "dup-V"})
	if err != nil {
		t.Fatal(err)
	}
	dupC1, err := docs.Create(ctx, ownerID, documentservice.CreateInput{ProjectID: dupProjectID, ParentID: &dupV.ID, Kind: entity.DocChapter, Title: "dup-C1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := docs.Delete(ctx, ownerID, dupC1.ID); err != nil {
		t.Fatal(err)
	}
	dupC2, err := docs.Create(ctx, ownerID, documentservice.CreateInput{ProjectID: dupProjectID, ParentID: &dupV.ID, Kind: entity.DocChapter, Title: "dup-C2"})
	if err != nil {
		t.Fatal(err)
	}
	if dupC2.SortKey != dupC1.SortKey {
		t.Fatalf("expected C2 to reuse the freed key: C1=%q C2=%q", dupC1.SortKey, dupC2.SortKey)
	}
	if err := docs.Delete(ctx, ownerID, dupC2.ID); err != nil {
		t.Fatal(err)
	}
	if err := docs.Delete(ctx, ownerID, dupV.ID); err != nil {
		t.Fatal(err)
	}
	restoredDup, err := docs.Untrash(ctx, ownerID, dupV.ID)
	if err != nil {
		t.Fatalf("restore subtree with internal duplicate sort keys: %v", err)
	}
	var restoredChildren, restoredKeys, restoredPaths int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(DISTINCT sort_key), count(DISTINCT path)
		FROM documents WHERE project_id = $1 AND parent_id = $2 AND deleted_at IS NULL`,
		dupProjectID, restoredDup.ID).Scan(&restoredChildren, &restoredKeys, &restoredPaths); err != nil {
		t.Fatal(err)
	}
	if restoredChildren != 2 || restoredKeys != 2 || restoredPaths != 2 {
		t.Fatalf("restored subtree not repaired: children=%d keys=%d paths=%d", restoredChildren, restoredKeys, restoredPaths)
	}
	var liveC1, liveC2 bool
	if err := pool.QueryRow(ctx, `SELECT (SELECT deleted_at IS NULL FROM documents WHERE id = $1),
		(SELECT deleted_at IS NULL FROM documents WHERE id = $2)`, dupC1.ID, dupC2.ID).Scan(&liveC1, &liveC2); err != nil {
		t.Fatal(err)
	}
	if !liveC1 || !liveC2 {
		t.Fatalf("restore semantics changed: C1 live=%v C2 live=%v", liveC1, liveC2)
	}
	var dupPaths int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM (
		SELECT path FROM documents WHERE project_id = $1 AND deleted_at IS NULL GROUP BY path HAVING count(*) > 1
	) AS duplicate`, dupProjectID).Scan(&dupPaths); err != nil {
		t.Fatal(err)
	}
	if dupPaths != 0 {
		t.Fatalf("restored subtree left %d duplicate live paths", dupPaths)
	}

	// Two consecutive validations exercise the repeatable-read transaction and
	// prove that the session-scoped plot lock is released between runs.
	gameProjectID := uuid.MustParse("00000000-0000-0000-0000-000000000050")
	if _, err := pool.Exec(ctx, `INSERT INTO projects (id, owner_id, name, kind) VALUES ($1, $2, 'game', 'game')`, gameProjectID, ownerID); err != nil {
		t.Fatal(err)
	}
	plotDoc, err := docs.Create(ctx, ownerID, documentservice.CreateInput{ProjectID: gameProjectID, Kind: entity.DocPlot, Title: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := docs.Create(ctx, ownerID, documentservice.CreateInput{ProjectID: gameProjectID, ParentID: &plotDoc.ID, Kind: entity.DocScene, Title: "scene"}); err != nil {
		t.Fatal(err)
	}
	plotSvc := plotservice.New(pool, reviewservice.New(pool, nil), nil)
	for run := 0; run < 2; run++ {
		if err := plotSvc.Revalidate(ctx, gameProjectID); err != nil {
			t.Fatalf("plot validation %d failed: %v", run+1, err)
		}
	}
}
