package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/great-magician-01/bard/internal/entity"
	"github.com/great-magician-01/bard/internal/events"
	"github.com/great-magician-01/bard/internal/jobs"
)

func (s *Service) projectSpec(kind string) entity.KindSpec {
	spec, _ := entity.SpecFor(kind)
	return spec
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func trimRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "（无）"
	}
	return s
}

func normalizeEntityName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func cleanAliases(name string, aliases []string) []string {
	seen := map[string]bool{strings.ToLower(strings.TrimSpace(name)): true}
	out := []string{}
	for _, a := range aliases {
		a = strings.TrimSpace(a)
		if a == "" || len([]rune(a)) > 80 {
			continue
		}
		key := strings.ToLower(a)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, a)
		if len(out) >= 20 {
			break
		}
	}
	return out
}

func levenshtein(a, b []rune) int {
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = minInt(minInt(cur[j-1]+1, prev[j]+1), prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

func nearName(a, b string) bool {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 || len(rb) == 0 {
		return false
	}
	if levenshtein(ra, rb) <= 1 {
		return true
	}
	if len(ra) >= 2 && len(rb) >= 2 && (strings.Contains(a, b) || strings.Contains(b, a)) {
		return true
	}
	return false
}

// ---------- extract ----------

type exEntity struct {
	TempID     string         `json:"temp_id"`
	Kind       string         `json:"kind"`
	Name       string         `json:"name"`
	Aliases    []string       `json:"aliases"`
	Summary    string         `json:"summary"`
	Attributes map[string]any `json:"attributes"`
	Confidence float64        `json:"confidence"`
	BlockID    string         `json:"block_id"`
	Quote      string         `json:"quote"`
}

type exMention struct {
	TempID     string  `json:"temp_id"`
	BlockID    string  `json:"block_id"`
	Quote      string  `json:"quote"`
	Resolution string  `json:"resolution"`
	Confidence float64 `json:"confidence"`
}

type exFact struct {
	TempID     string  `json:"temp_id"`
	Type       string  `json:"type"`
	Content    string  `json:"content"`
	BlockID    string  `json:"block_id"`
	Quote      string  `json:"quote"`
	Confidence float64 `json:"confidence"`
}

type exRelation struct {
	From        string `json:"from"`
	To          string `json:"to"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	BlockID     string `json:"block_id"`
	Quote       string `json:"quote"`
}

type exSetup struct {
	Title          string `json:"title"`
	Description    string `json:"description"`
	ExpectedPayoff string `json:"expected_payoff"`
	BlockID        string `json:"block_id"`
	Quote          string `json:"quote"`
}

type exPayoff struct {
	ForeshadowID string  `json:"foreshadow_id"`
	BlockID      string  `json:"block_id"`
	Quote        string  `json:"quote"`
	Confidence   float64 `json:"confidence"`
}

type extractOutput struct {
	Entities      []exEntity   `json:"entities"`
	Mentions      []exMention  `json:"mentions"`
	Facts         []exFact     `json:"facts"`
	Relations     []exRelation `json:"relations"`
	Foreshadowing struct {
		Setups  []exSetup  `json:"setups"`
		Payoffs []exPayoff `json:"payoffs"`
	} `json:"foreshadowing"`
}

func validFactType(t string) bool {
	switch t {
	case entity.FactState, entity.FactEvent, entity.FactRelation, entity.FactKnowledge, entity.FactTrait:
		return true
	}
	return false
}

func (s *Service) runExtract(ctx context.Context, job entity.AIJob) (res any, tin, tout int, profileID *uuid.UUID, pv string, err error) {
	meter := s.newRunMeter(job, entity.PurposeExtract)
	defer func() {
		tin, tout = meter.totals()
		meter.flush()
	}()
	if job.DocumentID == nil {
		return nil, 0, 0, nil, "", fmt.Errorf("extract job is missing document_id")
	}
	docID := *job.DocumentID
	doc, err := s.store.docForAI(ctx, docID)
	if err != nil {
		return nil, 0, 0, nil, "", err
	}
	meter.setProject(doc.ProjectID)
	// Register the failure handler before any fallible step: profile resolution
	// and the concurrency wait can fail too, and the document must never be left
	// without a definitive state. It only writes while this job's revision is
	// still current, so a stale job cannot clobber a newer run.
	defer func() {
		if err == nil {
			return
		}
		s.finishExtractFailure(ctx, job, doc, err)
	}()
	// Claim a model slot before touching the document: a job waiting behind the
	// profile concurrency limit must stay queued (and cancelable) instead of
	// showing 'running' while it waits for a slot.
	profile, apiKey, release, err := s.resolveProfileSlot(ctx, entity.PurposeExtract)
	if err != nil {
		return nil, 0, 0, nil, "", err
	}
	defer release()
	profileID = &profile.ID
	meter.setProfile(profile)
	_, _ = s.pool.Exec(ctx, `UPDATE documents SET analysis_state = 'running' WHERE id = $1 AND deleted_at IS NULL`, docID)
	s.publish(doc.ProjectID, events.Event{Type: "analysis.started", DocumentID: docID.String(), Rev: doc.Rev, JobID: job.ID.String()})
	if err = s.checkQuota(ctx, doc.ProjectID, doc.Settings); err != nil {
		return nil, 0, 0, profileID, "", err
	}
	spec := s.projectSpec(doc.ProjectKind)
	entities, err := s.store.loadEntities(ctx, doc.ProjectID)
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	var knownLines []string
	for _, e := range entities {
		line := "- " + e.Kind + " " + e.Name
		if len(e.Aliases) > 0 {
			line += "（别名：" + strings.Join(e.Aliases, "、") + "）"
		}
		knownLines = append(knownLines, line)
		if len(knownLines) >= 150 {
			break
		}
	}
	knownText := "（暂无）"
	if len(knownLines) > 0 {
		knownText = strings.Join(knownLines, "\n")
	}
	hints, err := s.store.dictHints(ctx, docID)
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	fsRows, err := s.store.openForeshadowing(ctx, doc.ProjectID)
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	annotated, ord, err := s.store.blockLines(ctx, docID)
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	if strings.TrimSpace(annotated) == "" {
		annotated = doc.Text
	}
	var allowedKinds, attrHints []string
	for _, ek := range spec.EntityKinds {
		allowedKinds = append(allowedKinds, ek.Kind)
		if len(ek.Fields) > 0 {
			var keys []string
			for _, f := range ek.Fields {
				keys = append(keys, f.Key)
			}
			attrHints = append(attrHints, ek.Kind+": "+strings.Join(keys, ", "))
		}
	}
	prompt, pv, err := s.renderSystem("extract", map[string]any{
		"ProjectKind":        doc.ProjectKind,
		"AllowedEntityKinds": strings.Join(allowedKinds, ", "),
		"AttributeHints":     strings.Join(attrHints, "；"),
		"KnownEntities":      knownText,
		"DictionaryHints":    hints,
		"OpenForeshadowing":  formatForeshadow(fsRows),
	})
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	ctxText, aerr := AssembleContext(ContextInput{
		ReserveTokens: EstimateTokens(prompt),
		MaxContext:    profile.Capabilities.MaxContext,
		MaxOutput:     profile.Capabilities.MaxOutput,
		Global:        "项目：" + doc.ProjectName + "（" + doc.ProjectKind + "）；文档：" + doc.Title + "（" + doc.Kind + "）",
		TargetLabel:   "待抽取正文（带块 ID）",
		Target:        annotated,
	})
	if aerr != nil {
		if errors.Is(aerr, ErrContextTooLong) {
			err = entity.BadRequest("context_too_long", "章节超出模型上下文长度，无法抽取")
		} else if errors.Is(aerr, ErrContextBudgetTooSmall) {
			err = entity.BadRequest("context_budget_too_small", "模型上下文窗口过小，无法容纳系统提示与输出预留，请调整模型能力配置")
		} else {
			err = aerr
		}
		return nil, 0, 0, profileID, pv, err
	}
	rawObj, usage, cerr := s.completeJSON(ctx, profile, apiKey, ChatRequest{
		BaseURL: profile.BaseURL, APIKey: apiKey, Model: profile.Model,
		Messages:    []Message{{Role: "system", Content: prompt}, {Role: "user", Content: ctxText}},
		Temperature: 0.1, MaxTokens: minInt(profile.Capabilities.MaxOutput, 4096),
	}, "extract")
	meter.add(usage)
	if cerr != nil {
		return nil, 0, 0, profileID, pv, cerr
	}
	var out extractOutput
	if err = json.Unmarshal([]byte(rawObj), &out); err != nil {
		err = fmt.Errorf("decode extract output: %w", err)
		return nil, 0, 0, profileID, pv, err
	}

	// ---- entity normalization ----
	allowedKindSet := map[string]bool{}
	for _, ek := range spec.EntityKinds {
		allowedKindSet[ek.Kind] = true
	}
	for i := range out.Entities {
		out.Entities[i].Kind = strings.ToLower(strings.TrimSpace(out.Entities[i].Kind))
		out.Entities[i].Name = strings.TrimSpace(out.Entities[i].Name)
		if out.Entities[i].Attributes == nil {
			out.Entities[i].Attributes = map[string]any{}
		}
	}
	lookup := map[string]uuid.UUID{}
	existingByID := map[uuid.UUID]entity.Entity{}
	for _, e := range entities {
		existingByID[e.ID] = e
		for _, n := range append([]string{e.Name}, e.Aliases...) {
			key := e.Kind + "|" + normalizeEntityName(n)
			if key == e.Kind+"|" {
				continue
			}
			if _, ok := lookup[key]; !ok {
				lookup[key] = e.ID
			}
		}
	}
	resolved := map[string]uuid.UUID{}
	var nearList []int
	seenTemp := map[string]uuid.UUID{}
	for i := range out.Entities {
		e := &out.Entities[i]
		if e.TempID == "" || !allowedKindSet[e.Kind] || e.Name == "" {
			continue
		}
		if id, ok := seenTemp[e.TempID]; ok {
			resolved[e.TempID] = id
			continue
		}
		norm := normalizeEntityName(e.Name)
		if norm == "" {
			continue
		}
		if id, ok := lookup[e.Kind+"|"+norm]; ok {
			resolved[e.TempID] = id
			seenTemp[e.TempID] = id
			continue
		}
		nearList = append(nearList, i)
	}
	if len(nearList) > 0 {
		var candLines []string
		candidateSet := map[uuid.UUID]entity.Entity{}
		for _, idx := range nearList {
			e := out.Entities[idx]
			norm := normalizeEntityName(e.Name)
			var matched []string
			for _, ex := range entities {
				if ex.Kind != e.Kind {
					continue
				}
				hit := false
				for _, n := range append([]string{ex.Name}, ex.Aliases...) {
					if nearName(norm, normalizeEntityName(n)) {
						hit = true
						break
					}
				}
				if hit {
					matched = append(matched, ex.ID.String())
					candidateSet[ex.ID] = ex
				}
			}
			if len(matched) > 0 {
				candLines = append(candLines, fmt.Sprintf("- temp_id=%s 名称「%s」类型=%s 近似候选=[%s]", e.TempID, e.Name, e.Kind, strings.Join(matched, ", ")))
			}
		}
		if len(candLines) > 0 {
			var existingLines []string
			for id, ex := range candidateSet {
				existingLines = append(existingLines, fmt.Sprintf("- id=%s 类型=%s 名称=%s 别名=%s 摘要=%s", id.String(), ex.Kind, ex.Name, strings.Join(ex.Aliases, "、"), trimRunes(ex.Summary, 80)))
			}
			nPrompt, nErr := RenderPrompt("normalize", map[string]any{
				"Candidates": strings.Join(candLines, "\n"),
				"Existing":   strings.Join(existingLines, "\n"),
			})
			if nErr == nil {
				nRaw, nUsage, callErr := s.completeJSON(ctx, profile, apiKey, ChatRequest{
					BaseURL: profile.BaseURL, APIKey: apiKey, Model: profile.Model,
					Messages:    []Message{{Role: "system", Content: nPrompt}, {Role: "user", Content: "请逐条判断候选新实体是否与已有实体是同一实体。"}},
					Temperature: 0, MaxTokens: minInt(profile.Capabilities.MaxOutput, 1024),
				}, "normalize")
				meter.add(nUsage)
				if callErr != nil {
					if IsRetryable(callErr) || errors.Is(callErr, context.Canceled) {
						err = callErr
						return nil, tin, tout, profileID, pv, err
					}
				} else {
					var dec struct {
						Decisions []struct {
							TempID        string  `json:"temp_id"`
							MatchEntityID *string `json:"match_entity_id"`
						} `json:"decisions"`
					}
					if json.Unmarshal([]byte(nRaw), &dec) == nil {
						for _, d := range dec.Decisions {
							if d.MatchEntityID == nil || *d.MatchEntityID == "" {
								continue
							}
							if id, e := uuid.Parse(*d.MatchEntityID); e == nil {
								if _, ok := candidateSet[id]; ok {
									resolved[d.TempID] = id
									seenTemp[d.TempID] = id
								}
							}
						}
					}
				}
			}
		}
	}

	// ---- transactional replacement ----
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, tin, tout, profileID, pv, err
	}
	defer tx.Rollback(ctx)
	// Lock the document and re-read current_rev before touching derived rows:
	// a concurrent save (or a second extraction) must never let an older
	// revision delete the newer run's results or roll analyzed_rev back.
	var currentRev int
	if err = tx.QueryRow(ctx, `SELECT current_rev FROM documents WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, docID).Scan(&currentRev); err != nil {
		return nil, tin, tout, profileID, pv, err
	}
	if currentRev != doc.Rev {
		if s.log != nil {
			s.log.Info("extract skipped: document changed during analysis",
				"document_id", docID.String(), "job_rev", doc.Rev, "current_rev", currentRev, "job_id", job.ID.String())
		}
		// Release the row lock before touching the queue (the jobs table has a
		// foreign key back to this document row).
		_ = tx.Rollback(ctx)
		s.scheduleReextract(job, doc)
		return map[string]any{"skipped": true, "reason": "stale_rev", "rev": doc.Rev, "current_rev": currentRev}, tin, tout, profileID, pv, nil
	}
	createdCount := 0
	createdByNorm := map[string]uuid.UUID{}
	enriched := map[uuid.UUID]bool{}
	for i := range out.Entities {
		e := &out.Entities[i]
		if e.TempID == "" || !allowedKindSet[e.Kind] || e.Name == "" {
			continue
		}
		if id, ok := resolved[e.TempID]; ok {
			// Enrich unverified AI entities without touching verified or user cards.
			if ex, exists := existingByID[id]; exists && ex.Source == entity.SourceAI && !ex.Verified && !enriched[id] {
				enriched[id] = true
				attrsJSON, _ := json.Marshal(e.Attributes)
				summary := trimRunes(strings.TrimSpace(e.Summary), 2000)
				if _, uerr := tx.Exec(ctx, `UPDATE entities SET
						summary = CASE WHEN summary = '' THEN $2 ELSE summary END,
						attributes = attributes || $3::jsonb, updated_at = now()
					WHERE id = $1 AND source = 'ai' AND verified = false`, id, summary, attrsJSON); uerr != nil {
					err = uerr
					return nil, tin, tout, profileID, pv, err
				}
			}
			continue
		}
		key := e.Kind + "|" + normalizeEntityName(e.Name)
		if id, ok := createdByNorm[key]; ok {
			resolved[e.TempID] = id
			continue
		}
		if id, ok := lookup[key]; ok {
			resolved[e.TempID] = id
			continue
		}
		aliasesJSON, _ := json.Marshal(cleanAliases(e.Name, e.Aliases))
		attrsJSON, _ := json.Marshal(e.Attributes)
		var id uuid.UUID
		insErr := tx.QueryRow(ctx, `INSERT INTO entities
				(project_id, kind, name, aliases, summary, attributes, source, status, verified, confidence, origin_document_id)
			VALUES ($1, $2, $3, $4, $5, $6, 'ai', 'pending', false, $7, $8)
			ON CONFLICT (project_id, kind, lower(name)) WHERE status <> 'merged' DO NOTHING
			RETURNING id`,
			doc.ProjectID, e.Kind, e.Name, aliasesJSON, trimRunes(e.Summary, 4000), attrsJSON,
			clampConfidence(e.Confidence), docID).Scan(&id)
		if errors.Is(insErr, pgx.ErrNoRows) {
			if err = tx.QueryRow(ctx, `SELECT id FROM entities WHERE project_id = $1 AND kind = $2 AND lower(name) = lower($3) AND status <> 'merged'`,
				doc.ProjectID, e.Kind, e.Name).Scan(&id); err != nil {
				return nil, tin, tout, profileID, pv, err
			}
		} else if insErr != nil {
			err = insErr
			return nil, tin, tout, profileID, pv, err
		} else {
			createdCount++
		}
		resolved[e.TempID] = id
		createdByNorm[key] = id
		lookup[key] = id
	}

	delStmts := []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM entity_mentions WHERE document_id = $1 AND origin = 'ai'`, []any{docID}},
		{`DELETE FROM entity_facts WHERE document_id = $1 AND verified = false`, []any{docID}},
		{`DELETE FROM entity_relations WHERE document_id = $1 AND source = 'ai' AND verified = false`, []any{docID}},
		{`DELETE FROM foreshadowing WHERE project_id = $1 AND setup_document_id = $2 AND source = 'ai' AND verified = false AND status = 'candidate'`, []any{doc.ProjectID, docID}},
	}
	for _, st := range delStmts {
		if _, err = tx.Exec(ctx, st.sql, st.args...); err != nil {
			return nil, tin, tout, profileID, pv, err
		}
	}

	mentionCount := 0
	for _, m := range out.Mentions {
		eid, ok := resolved[m.TempID]
		if !ok {
			continue
		}
		blockID := strings.TrimSpace(m.BlockID)
		if blockID != "" {
			if _, exists := ord[blockID]; !exists {
				blockID = ""
			}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO entity_mentions (project_id, entity_id, document_id, rev, block_id, quote, origin)
			VALUES ($1, $2, $3, $4, $5, $6, 'ai')`,
			doc.ProjectID, eid, docID, doc.Rev, blockID, trimRunes(strings.TrimSpace(m.Quote), 300)); err != nil {
			return nil, tin, tout, profileID, pv, err
		}
		mentionCount++
	}

	factCount := 0
	for _, f := range out.Facts {
		eid, ok := resolved[f.TempID]
		if !ok || !validFactType(f.Type) || strings.TrimSpace(f.Content) == "" {
			continue
		}
		blockID := strings.TrimSpace(f.BlockID)
		blockOrd := 0
		if blockID != "" {
			if n, exists := ord[blockID]; exists {
				blockOrd = n
			} else {
				blockID = ""
			}
		}
		var conf *float64
		if f.Confidence > 0 {
			c := clampConfidence(f.Confidence)
			conf = &c
		}
		if _, err = tx.Exec(ctx, `INSERT INTO entity_facts
				(project_id, entity_id, document_id, rev, block_id, block_ord, fact_type, content, quote, confidence, verified)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, false)`,
			doc.ProjectID, eid, docID, doc.Rev, blockID, blockOrd, f.Type, trimRunes(strings.TrimSpace(f.Content), 2000),
			trimRunes(strings.TrimSpace(f.Quote), 300), conf); err != nil {
			return nil, tin, tout, profileID, pv, err
		}
		factCount++
	}

	relationCount := 0
	for _, r := range out.Relations {
		from, okFrom := resolved[r.From]
		to, okTo := resolved[r.To]
		if !okFrom || !okTo || from == to {
			continue
		}
		kind := trimRunes(strings.TrimSpace(r.Kind), 60)
		if kind == "" {
			kind = "关系"
		}
		blockID := strings.TrimSpace(r.BlockID)
		if blockID != "" {
			if _, exists := ord[blockID]; !exists {
				blockID = ""
			}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO entity_relations
				(project_id, from_entity_id, to_entity_id, kind, description, source, verified, document_id, block_id, quote)
			VALUES ($1, $2, $3, $4, $5, 'ai', false, $6, $7, $8)
			ON CONFLICT (from_entity_id, to_entity_id, kind) DO UPDATE SET
				description = EXCLUDED.description, document_id = EXCLUDED.document_id,
				block_id = EXCLUDED.block_id, quote = EXCLUDED.quote, source = 'ai', updated_at = now()
			WHERE entity_relations.verified = false`,
			doc.ProjectID, from, to, kind, trimRunes(strings.TrimSpace(r.Description), 1000), docID, blockID,
			trimRunes(strings.TrimSpace(r.Quote), 300)); err != nil {
			return nil, tin, tout, profileID, pv, err
		}
		relationCount++
	}

	setupCount := 0
	setupSeen := map[string]bool{}
	for _, st := range out.Foreshadowing.Setups {
		title := trimRunes(strings.TrimSpace(st.Title), 160)
		if title == "" || setupSeen[title] {
			continue
		}
		setupSeen[title] = true
		blockID := strings.TrimSpace(st.BlockID)
		if blockID != "" {
			if _, exists := ord[blockID]; !exists {
				blockID = ""
			}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO foreshadowing
				(project_id, title, description, status, source, verified, setup_document_id, setup_block_id, setup_quote, expected_payoff)
			VALUES ($1, $2, $3, 'candidate', 'ai', false, $4, $5, $6, $7)`,
			doc.ProjectID, title, trimRunes(strings.TrimSpace(st.Description), 1000), docID, blockID,
			trimRunes(strings.TrimSpace(st.Quote), 300), trimRunes(strings.TrimSpace(st.ExpectedPayoff), 300)); err != nil {
			return nil, tin, tout, profileID, pv, err
		}
		setupCount++
	}
	for _, po := range out.Foreshadowing.Payoffs {
		fid, e := uuid.Parse(strings.TrimSpace(po.ForeshadowID))
		if e != nil {
			continue
		}
		blockID := strings.TrimSpace(po.BlockID)
		if blockID != "" {
			if _, exists := ord[blockID]; !exists {
				blockID = ""
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE foreshadowing SET payoff_detected = true, payoff_document_id = $2,
				payoff_block_id = $3, payoff_quote = $4, updated_at = now()
			WHERE id = $1 AND project_id = $5 AND status IN ('candidate', 'open')`,
			fid, docID, blockID, trimRunes(strings.TrimSpace(po.Quote), 300), doc.ProjectID); err != nil {
			return nil, tin, tout, profileID, pv, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE documents SET analyzed_rev = $2,
			analysis_state = CASE WHEN current_rev = $2 THEN 'idle' ELSE analysis_state END
		WHERE id = $1 AND current_rev = $2 AND analyzed_rev <= $2`, docID, doc.Rev); err != nil {
		return nil, tin, tout, profileID, pv, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, tin, tout, profileID, pv, err
	}

	if s.queue != nil {
		now := time.Now()
		if _, qerr := s.queue.Enqueue(ctx, jobs.EnqueueParams{
			ProjectID: &doc.ProjectID, DocumentID: &docID, Kind: entity.JobSummarize,
			DedupeKey: "summarize:" + docID.String(), Payload: map[string]any{"document_id": docID.String()},
			RequestedBy: job.RequestedBy, RunAfter: &now,
		}); qerr != nil && s.log != nil {
			s.log.Warn("enqueue summarize failed", "error", qerr, "document_id", docID.String())
		}
	}
	s.publish(doc.ProjectID, events.Event{Type: "analysis.completed", DocumentID: docID.String(), Rev: doc.Rev, JobID: job.ID.String()})
	s.publish(doc.ProjectID, events.Event{Type: "entities.changed"})
	s.publish(doc.ProjectID, events.Event{Type: "foreshadowing.changed"})
	result := map[string]any{
		"entities_created": createdCount, "entities_matched": len(resolved) - createdCount,
		"mentions": mentionCount, "facts": factCount, "relations": relationCount, "foreshadowing": setupCount,
	}
	return result, tin, tout, profileID, pv, nil
}

// scheduleReextract converges a stale extraction job: the document moved to a
// newer revision while the job was running, so the job cannot write its result,
// but the document must still end in a definitive state.
//
//   - Already analysed at the current revision: converge to idle.
//   - Otherwise re-queue extraction atomically. The dedupe key only conflicts
//     with queued rows, so concurrent stale jobs (each of which sees the other
//     as running) can neither skip the requeue nor create duplicates.
//   - If the requeue fails: mark failed and publish analysis.failed, so the
//     document is never left stuck in running.
func (s *Service) scheduleReextract(job entity.AIJob, doc *docInfo) {
	if doc == nil {
		return
	}
	// Detach from the job context: convergence must complete even while the job
	// itself is being torn down.
	bg, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var currentRev, analyzedRev int
	err := s.pool.QueryRow(bg, `SELECT current_rev, analyzed_rev FROM documents
		WHERE id = $1 AND deleted_at IS NULL`, doc.ID).Scan(&currentRev, &analyzedRev)
	if errors.Is(err, pgx.ErrNoRows) {
		return // document deleted, nothing to converge
	}
	if err != nil {
		s.failAnalysis(bg, doc, job, "读取文档状态失败："+err.Error())
		return
	}
	if analyzedRev >= currentRev {
		if _, uerr := s.pool.Exec(bg, `UPDATE documents SET analysis_state = 'idle'
			WHERE id = $1 AND deleted_at IS NULL AND analyzed_rev >= current_rev`, doc.ID); uerr != nil && s.log != nil {
			s.log.Warn("converge analysis idle failed", "error", uerr, "document_id", doc.ID.String())
		}
		s.publish(doc.ProjectID, events.Event{Type: "analysis.completed", DocumentID: doc.ID.String(), Rev: currentRev, JobID: job.ID.String()})
		return
	}
	if s.queue == nil {
		s.failAnalysis(bg, doc, job, "任务队列未启用，无法重新排队抽取")
		return
	}
	now := time.Now()
	queued, qerr := s.queue.Enqueue(bg, jobs.EnqueueParams{
		ProjectID: &doc.ProjectID, DocumentID: &doc.ID, Kind: entity.JobExtract,
		DedupeKey: "extract:" + doc.ID.String(), Payload: map[string]any{"document_id": doc.ID.String()},
		RequestedBy: job.RequestedBy, RunAfter: &now,
	})
	if qerr != nil {
		s.failAnalysis(bg, doc, job, "重新排队抽取失败："+qerr.Error())
		return
	}
	if _, uerr := s.pool.Exec(bg, `UPDATE documents SET analysis_state = 'queued'
		WHERE id = $1 AND deleted_at IS NULL`, doc.ID); uerr != nil && s.log != nil {
		s.log.Warn("mark analysis queued failed", "error", uerr, "document_id", doc.ID.String())
	}
	s.publish(doc.ProjectID, events.Event{Type: "analysis.queued", DocumentID: doc.ID.String(), Rev: currentRev, JobID: queued.ID.String(), Status: entity.JobQueued})
}

// failAnalysis records that extraction stopped for a document and announces it,
// so a document can never silently stay in running.
func (s *Service) failAnalysis(ctx context.Context, doc *docInfo, job entity.AIJob, reason string) {
	if _, err := s.pool.Exec(ctx, `UPDATE documents SET analysis_state = 'failed'
		WHERE id = $1 AND deleted_at IS NULL`, doc.ID); err != nil && s.log != nil {
		s.log.Warn("mark analysis failed failed", "error", err, "document_id", doc.ID.String())
	}
	s.publish(doc.ProjectID, events.Event{Type: "analysis.failed", DocumentID: doc.ID.String(), Rev: doc.Rev, JobID: job.ID.String(), Message: trimRunes(reason, 300)})
}

// extractFailureState decides the analysis_state a failed extraction leaves on
// the document. A shutdown release keeps it queued because the worker requeues
// the job without spending an attempt; a retryable error below the attempt
// limit also keeps it queued; every other error is a final failure.
//
// Retryability uses jobs.RetryableError, the same classification the worker
// applies when it decides whether to requeue the job, so the document state and
// the job state can never disagree.
func extractFailureState(err error, attempts, maxAttempts int, shuttingDown bool) string {
	if err == nil {
		return ""
	}
	if shuttingDown {
		return entity.AnalysisQueued
	}
	if jobs.RetryableError(err) && attempts < maxAttempts {
		return entity.AnalysisQueued
	}
	return entity.AnalysisFailed
}

// finishExtractFailure persists the post-failure analysis state. It only
// applies while the document still matches this job's revision and is in the
// running/queued state this job owns, so a stale job can never clobber a newer
// job's state.
func (s *Service) finishExtractFailure(ctx context.Context, job entity.AIJob, doc *docInfo, cause error) {
	if doc == nil {
		return
	}
	state := extractFailureState(cause, job.Attempts, job.MaxAttempts, ctx.Err() != nil)
	if state == "" {
		return
	}
	bg, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tag, uerr := s.pool.Exec(bg, `UPDATE documents SET analysis_state = $2
		WHERE id = $1 AND deleted_at IS NULL AND current_rev = $3
		  AND analysis_state IN ('running', 'queued')`,
		doc.ID, state, doc.Rev)
	if uerr != nil {
		if s.log != nil {
			s.log.Warn("update analysis state failed", "error", uerr, "document_id", doc.ID.String())
		}
		return
	}
	if tag.RowsAffected() == 0 {
		return
	}
	if state == entity.AnalysisFailed {
		s.publish(doc.ProjectID, events.Event{Type: "analysis.failed", DocumentID: doc.ID.String(), Rev: doc.Rev, JobID: job.ID.String(), Message: trimRunes(cause.Error(), 300)})
	}
}

func clampConfidence(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func (s *Service) renderSystem(name string, data any) (string, string, error) {
	prompt, err := RenderPrompt(name, data)
	if err != nil {
		return "", "", err
	}
	return prompt, PromptVersion(name), nil
}

// ---------- summarize ----------

func (s *Service) runSummarize(ctx context.Context, job entity.AIJob) (res any, tin, tout int, profileID *uuid.UUID, pv string, err error) {
	meter := s.newRunMeter(job, entity.PurposeSummarize)
	defer func() {
		tin, tout = meter.totals()
		meter.flush()
	}()
	if job.DocumentID == nil {
		return nil, 0, 0, nil, "", fmt.Errorf("summarize job is missing document_id")
	}
	doc, err := s.store.docForAI(ctx, *job.DocumentID)
	if err != nil {
		return nil, 0, 0, nil, "", err
	}
	meter.setProject(doc.ProjectID)
	if strings.TrimSpace(doc.Text) == "" {
		return map[string]any{"skipped": true}, 0, 0, nil, "", nil
	}
	profile, apiKey, release, err := s.resolveProfileSlot(ctx, entity.PurposeSummarize)
	if err != nil {
		return nil, 0, 0, nil, "", err
	}
	defer release()
	profileID = &profile.ID
	meter.setProfile(profile)
	if err = s.checkQuota(ctx, doc.ProjectID, doc.Settings); err != nil {
		return nil, 0, 0, profileID, "", err
	}
	prompt, pv, err := s.renderSystem("summarize", map[string]any{"Title": doc.Title, "MaxChars": 200})
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	maxOut := minInt(profile.Capabilities.MaxOutput, 1024)
	ctxIn := ContextInput{
		ReserveTokens: EstimateTokens(prompt),
		MaxContext:    profile.Capabilities.MaxContext, MaxOutput: maxOut,
		Global:      "项目：" + doc.ProjectName + "（" + doc.ProjectKind + "）",
		TargetLabel: "章节正文", Target: doc.Text,
	}
	buildCtx := func(target string) (string, error) {
		in := ctxIn
		in.Target = target
		return AssembleContext(in)
	}
	ctxText, aerr := buildCtx(doc.Text)
	if aerr != nil {
		if errors.Is(aerr, ErrContextTooLong) {
			trimmed, terr := FitTargetToContext(ctxIn)
			if terr != nil {
				aerr = terr
			} else {
				ctxText, aerr = buildCtx(trimmed)
			}
		}
		if aerr != nil {
			err = aerr
			return nil, 0, 0, profileID, pv, err
		}
	}
	raw, usage, cerr := s.completeJSON(ctx, profile, apiKey, ChatRequest{
		BaseURL: profile.BaseURL, APIKey: apiKey, Model: profile.Model,
		Messages:    []Message{{Role: "system", Content: prompt}, {Role: "user", Content: ctxText}},
		Temperature: 0.2, MaxTokens: maxOut,
	}, "summary")
	meter.add(usage)
	if cerr != nil {
		err = cerr
		return nil, 0, 0, profileID, pv, err
	}
	var parsed struct {
		Summary string `json:"summary"`
	}
	if err = json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, tin, tout, profileID, pv, err
	}
	summary := trimRunes(strings.TrimSpace(parsed.Summary), 200)
	if _, err = s.pool.Exec(ctx, `INSERT INTO document_summaries
			(document_id, project_id, rev, summary, model_profile_id, prompt_version, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, now())
		ON CONFLICT (document_id) DO UPDATE SET rev = EXCLUDED.rev, summary = EXCLUDED.summary,
			model_profile_id = EXCLUDED.model_profile_id, prompt_version = EXCLUDED.prompt_version, updated_at = now()`,
		doc.ID, doc.ProjectID, doc.Rev, summary, profile.ID, pv); err != nil {
		return nil, tin, tout, profileID, pv, err
	}
	if s.queue != nil {
		now := time.Now()
		_, _ = s.queue.Enqueue(ctx, jobs.EnqueueParams{
			ProjectID: &doc.ProjectID, Kind: entity.JobRollup,
			DedupeKey: "rollup:" + doc.ProjectID.String(), Payload: map[string]any{"project_id": doc.ProjectID.String()},
			RequestedBy: job.RequestedBy, RunAfter: &now,
		})
	}
	s.publish(doc.ProjectID, events.Event{Type: "summary.completed", DocumentID: doc.ID.String(), Rev: doc.Rev})
	return map[string]any{"summary": summary}, tin, tout, profileID, pv, nil
}

// ---------- rollup ----------

type summaryRow struct {
	DocID       uuid.UUID
	Title       string
	Summary     string
	ParentID    *uuid.UUID
	ParentTitle string
}

func (s *Service) runRollup(ctx context.Context, job entity.AIJob) (res any, tin, tout int, profileID *uuid.UUID, pv string, err error) {
	meter := s.newRunMeter(job, entity.PurposeSummarize)
	defer func() {
		tin, tout = meter.totals()
		meter.flush()
	}()
	if job.ProjectID == nil {
		return nil, 0, 0, nil, "", fmt.Errorf("rollup job is missing project_id")
	}
	projectID := *job.ProjectID
	meter.setProject(projectID)
	var projectName string
	var rawSettings []byte
	err = s.pool.QueryRow(ctx, `SELECT name, settings FROM projects WHERE id = $1 AND deleted_at IS NULL`, projectID).
		Scan(&projectName, &rawSettings)
	if err != nil {
		return nil, 0, 0, nil, "", err
	}
	// Rollup spends the project's quota, so it must read the project's real
	// settings instead of global defaults.
	settings := entity.ParseSettings(rawSettings)
	rows, err := s.pool.Query(ctx, `SELECT d.id, d.title, s.summary, d.parent_id, COALESCE(par.title, '')
		FROM document_summaries s JOIN documents d ON d.id = s.document_id
		LEFT JOIN documents par ON par.id = d.parent_id
		WHERE s.project_id = $1 AND d.deleted_at IS NULL AND d.kind IN ('chapter','scene')
		ORDER BY d.path COLLATE "C"`, projectID)
	if err != nil {
		return nil, 0, 0, nil, "", err
	}
	var all []summaryRow
	for rows.Next() {
		var r summaryRow
		if err := rows.Scan(&r.DocID, &r.Title, &r.Summary, &r.ParentID, &r.ParentTitle); err != nil {
			rows.Close()
			return nil, 0, 0, nil, "", err
		}
		if strings.TrimSpace(r.Summary) != "" {
			all = append(all, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, 0, nil, "", err
	}
	if len(all) == 0 {
		return map[string]any{"skipped": true}, 0, 0, nil, "", nil
	}
	profile, apiKey, release, err := s.resolveProfileSlot(ctx, entity.PurposeSummarize)
	if err != nil {
		return nil, 0, 0, nil, "", err
	}
	defer release()
	profileID = &profile.ID
	meter.setProfile(profile)
	if err = s.checkQuota(ctx, projectID, settings); err != nil {
		return nil, 0, 0, profileID, "", err
	}
	type scope struct {
		key, label string
		items      []summaryRow
	}
	scopes := []scope{{key: "book", label: "全书", items: all}}
	grouped := map[uuid.UUID]*scope{}
	var groupOrder []uuid.UUID
	for _, r := range all {
		if r.ParentID == nil {
			continue
		}
		g, ok := grouped[*r.ParentID]
		if !ok {
			g = &scope{key: "volume:" + r.ParentID.String(), label: "「" + r.ParentTitle + "」", items: nil}
			grouped[*r.ParentID] = g
			groupOrder = append(groupOrder, *r.ParentID)
		}
		g.items = append(g.items, r)
	}
	for _, id := range groupOrder {
		if len(grouped[id].items) >= 2 {
			scopes = append(scopes, *grouped[id])
		}
	}
	processed := 0
	for _, sc := range scopes {
		var lines []string
		for _, r := range sc.items {
			lines = append(lines, "《"+r.Title+"》："+r.Summary)
		}
		content := strings.Join(lines, "\n")
		sum := sha256.Sum256([]byte(content))
		hash := hex.EncodeToString(sum[:8])
		var existing string
		_ = s.pool.QueryRow(ctx, `SELECT source_rev FROM project_rollups WHERE project_id = $1 AND scope = $2`, projectID, sc.key).Scan(&existing)
		if existing == hash {
			continue
		}
		maxChars := 400
		if strings.HasPrefix(sc.key, "volume:") {
			maxChars = 260
		}
		prompt, ver, perr := s.renderSystem("rollup", map[string]any{"Scope": sc.label, "MaxChars": maxChars})
		if perr != nil {
			err = perr
			return nil, tin, tout, profileID, pv, err
		}
		pv = ver
		maxOut := minInt(profile.Capabilities.MaxOutput, 1200)
		target, berr := FitTargetToContext(ContextInput{
			ReserveTokens: EstimateTokens(prompt),
			MaxContext:    profile.Capabilities.MaxContext, MaxOutput: maxOut,
			Target: content,
		})
		if berr != nil {
			err = berr
			return nil, tin, tout, profileID, pv, err
		}
		raw, usage, cerr := s.completeJSON(ctx, profile, apiKey, ChatRequest{
			BaseURL: profile.BaseURL, APIKey: apiKey, Model: profile.Model,
			Messages:    []Message{{Role: "system", Content: prompt}, {Role: "user", Content: "章节摘要：\n" + target}},
			Temperature: 0.2, MaxTokens: maxOut,
		}, "rollup_summary")
		meter.add(usage)
		if cerr != nil {
			err = cerr
			return nil, tin, tout, profileID, pv, err
		}
		var parsed struct {
			Summary string `json:"summary"`
		}
		if jerr := json.Unmarshal([]byte(raw), &parsed); jerr != nil {
			err = jerr
			return nil, tin, tout, profileID, pv, err
		}
		summary := trimRunes(strings.TrimSpace(parsed.Summary), maxChars)
		if _, err = s.pool.Exec(ctx, `INSERT INTO project_rollups
				(project_id, scope, summary, source_rev, model_profile_id, prompt_version, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, now())
			ON CONFLICT (project_id, scope) DO UPDATE SET summary = EXCLUDED.summary, source_rev = EXCLUDED.source_rev,
				model_profile_id = EXCLUDED.model_profile_id, prompt_version = EXCLUDED.prompt_version, updated_at = now()`,
			projectID, sc.key, summary, hash, profile.ID, pv); err != nil {
			return nil, tin, tout, profileID, pv, err
		}
		processed++
	}
	s.publish(projectID, events.Event{Type: "rollup.completed", JobID: job.ID.String()})
	return map[string]any{"scopes": processed}, tin, tout, profileID, pv, nil
}

type aiFinding struct {
	Category   string                   `json:"category"`
	Severity   string                   `json:"severity"`
	BlockID    string                   `json:"block_id"`
	Quote      string                   `json:"quote"`
	Title      string                   `json:"title"`
	Message    string                   `json:"message"`
	Suggestion string                   `json:"suggestion"`
	Evidence   []entity.FindingEvidence `json:"evidence"`
}

func normalizeSeverity(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "error", "critical", "high", "fatal", "severe":
		return entity.SeverityError
	case "warn", "warning", "medium", "moderate":
		return entity.SeverityWarn
	case "info", "low", "hint", "minor":
		return entity.SeverityInfo
	default:
		return entity.SeverityWarn
	}
}

func reviewCategoryLabel(cat string) string {
	switch cat {
	case "continuity":
		return "前后矛盾"
	case "ooc":
		return "角色 OOC"
	case "foreshadow":
		return "伏笔"
	case "setting":
		return "设定冲突"
	case "numeric":
		return "数值与剧情"
	case "prose":
		return "文笔节奏"
	case "branch":
		return "剧情分支"
	}
	return cat
}

// ---------- review ----------

func (s *Service) runReview(ctx context.Context, job entity.AIJob) (res any, tin, tout int, profileID *uuid.UUID, pv string, err error) {
	meter := s.newRunMeter(job, entity.PurposeReview)
	defer func() {
		tin, tout = meter.totals()
		meter.flush()
	}()
	if job.DocumentID == nil {
		return nil, 0, 0, nil, "", fmt.Errorf("review job is missing document_id")
	}
	var pl struct {
		Group      string `json:"group"`
		DocumentID string `json:"document_id"`
	}
	_ = json.Unmarshal(job.Payload, &pl)
	if pl.Group == "" {
		pl.Group = "consistency"
	}
	doc, err := s.store.docForAI(ctx, *job.DocumentID)
	if err != nil {
		return nil, 0, 0, nil, "", err
	}
	if doc.Kind != entity.DocChapter && doc.Kind != entity.DocScene {
		return nil, 0, 0, nil, "", fmt.Errorf("document kind %q cannot be reviewed", doc.Kind)
	}
	spec := s.projectSpec(doc.ProjectKind)
	allowedAll := map[string]bool{}
	for _, ri := range spec.ReviewItems {
		allowedAll[ri.Key] = true
	}
	var promptName string
	var groupLabel string
	var groupCats []string
	switch pl.Group {
	case "consistency":
		promptName, groupLabel = "review_consistency", "一致性审稿（前后矛盾、设定冲突、数值）"
		groupCats = []string{"continuity", "setting", "numeric"}
	case "character":
		promptName, groupLabel = "review_character", "角色伏笔审稿（OOC、伏笔）"
		groupCats = []string{"ooc", "foreshadow"}
	case "prose":
		promptName, groupLabel = "review_prose", "文笔节奏审稿"
		groupCats = []string{"prose"}
	default:
		return nil, 0, 0, nil, "", fmt.Errorf("unknown review group %q", pl.Group)
	}
	var categories []string
	allowedSet := map[string]bool{}
	for _, c := range groupCats {
		if allowedAll[c] {
			categories = append(categories, c)
			allowedSet[c] = true
		}
	}
	if len(categories) == 0 {
		return map[string]any{"skipped": true}, 0, 0, nil, "", nil
	}
	meter.setProject(doc.ProjectID)
	profile, apiKey, release, err := s.resolveProfileSlot(ctx, entity.PurposeReview)
	if err != nil {
		return nil, 0, 0, nil, "", err
	}
	defer release()
	profileID = &profile.ID
	meter.setProfile(profile)
	if err = s.checkQuota(ctx, doc.ProjectID, doc.Settings); err != nil {
		return nil, 0, 0, profileID, "", err
	}

	entities, err := s.store.loadEntities(ctx, doc.ProjectID)
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	mentioned, err := s.store.mentionedEntityIDs(ctx, doc.ID)
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	mentionedList := make([]entity.Entity, 0, len(mentioned))
	otherList := make([]entity.Entity, 0)
	for _, e := range entities {
		if mentioned[e.ID] {
			mentionedList = append(mentionedList, e)
		} else {
			otherList = append(otherList, e)
		}
	}
	sort.SliceStable(mentionedList, func(i, j int) bool { return len(mentionedList[i].Summary) > len(mentionedList[j].Summary) })
	entityLayer := "【本章出场实体】\n" + strings.TrimSpace(entityCards(spec, mentionedList, false))
	if len(mentionedList) == 0 {
		entityLayer = "【本章出场实体】\n（字典未匹配到，以下为项目角色与规则设定）"
	}
	otherCards := strings.TrimSpace(entityCards(spec, otherList, false))
	if otherCards != "" {
		entityLayer += "\n【其他相关设定】\n" + otherCards
	}
	facts, err := s.store.factsBefore(ctx, doc.ProjectID, doc.Path, 200)
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	if len(facts) > 0 {
		entityLayer += "\n【截至本章之前的事实时间线】\n" + formatFacts(facts)
	}
	summaryText, err := s.store.priorSummaries(ctx, doc.ProjectID, doc.Path, 3)
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	prevTail, err := s.store.prevDocTail(ctx, doc.ProjectID, doc.Path, 400)
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	recent := ""
	if summaryText != "" {
		recent = "前序章节摘要：\n" + summaryText
	}
	if prevTail != "" {
		recent += "\n\n上一章结尾原文：\n" + prevTail
	}
	fsRows, err := s.store.openForeshadowing(ctx, doc.ProjectID)
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	annotated, ord, err := s.store.blockLines(ctx, doc.ID)
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	if strings.TrimSpace(annotated) == "" {
		return map[string]any{"skipped": true, "reason": "empty document"}, 0, 0, profileID, "", nil
	}
	prompt, pv, err := s.renderSystem(promptName, map[string]any{
		"ProjectKind":       doc.ProjectKind,
		"AllowedCategories": strings.Join(categories, ", "),
		"GroupLabel":        groupLabel,
	})
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	maxOut := minInt(profile.Capabilities.MaxOutput, 4096)
	ctxText, aerr := AssembleContext(ContextInput{
		ReserveTokens: EstimateTokens(prompt),
		MaxContext:    profile.Capabilities.MaxContext, MaxOutput: maxOut,
		Global:        "项目：" + doc.ProjectName + "（" + doc.ProjectKind + "）；待审文档：" + doc.Title,
		Entities:      entityLayer,
		Foreshadowing: formatForeshadow(fsRows),
		Recent:        recent,
		TargetLabel:   "目标章节（待审正文，带块 ID）",
		Target:        annotated,
	})
	if aerr != nil {
		if errors.Is(aerr, ErrContextTooLong) {
			err = entity.BadRequest("context_too_long", "章节过长，超出模型上下文，无法完成审稿")
		} else if errors.Is(aerr, ErrContextBudgetTooSmall) {
			err = entity.BadRequest("context_budget_too_small", "模型上下文窗口过小，无法容纳系统提示与输出预留，请调整模型能力配置")
		} else {
			err = aerr
		}
		return nil, 0, 0, profileID, pv, err
	}
	raw, usage, cerr := s.completeJSON(ctx, profile, apiKey, ChatRequest{
		BaseURL: profile.BaseURL, APIKey: apiKey, Model: profile.Model,
		Messages:    []Message{{Role: "system", Content: prompt}, {Role: "user", Content: ctxText}},
		Temperature: 0.2, MaxTokens: maxOut,
	}, "findings")
	meter.add(usage)
	if cerr != nil {
		err = cerr
		return nil, 0, 0, profileID, pv, err
	}
	var parsed struct {
		Findings []aiFinding `json:"findings"`
	}
	if err = json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, tin, tout, profileID, pv, err
	}
	candidates := make([]entity.FindingCandidate, 0, len(parsed.Findings))
	for _, f := range parsed.Findings {
		cat := strings.ToLower(strings.TrimSpace(f.Category))
		if !allowedSet[cat] {
			continue
		}
		msg := trimRunes(strings.TrimSpace(f.Message), 2000)
		if msg == "" {
			continue
		}
		blockID := strings.TrimSpace(f.BlockID)
		if blockID != "" {
			if _, ok := ord[blockID]; !ok {
				blockID = ""
			}
		}
		title := trimRunes(strings.TrimSpace(f.Title), 160)
		if title == "" {
			title = reviewCategoryLabel(cat)
		}
		ev := make([]entity.FindingEvidence, 0, len(f.Evidence))
		for i, e := range f.Evidence {
			if i >= 8 {
				break
			}
			ev = append(ev, entity.FindingEvidence{
				Type: trimRunes(strings.TrimSpace(e.Type), 20),
				ID:   trimRunes(strings.TrimSpace(e.ID), 80),
				Note: trimRunes(strings.TrimSpace(e.Note), 300),
			})
		}
		candidates = append(candidates, entity.FindingCandidate{
			Category: cat, Severity: normalizeSeverity(f.Severity), BlockID: blockID,
			Quote: trimRunes(strings.TrimSpace(f.Quote), 500), Title: title, Message: msg,
			Suggestion: trimRunes(strings.TrimSpace(f.Suggestion), 1000), Evidence: ev,
		})
	}
	if err = s.review.ReplaceFindings(ctx, doc.ProjectID, doc.ID, entity.FindingSourceAI, categories, doc.Rev, candidates, &job.ID); err != nil {
		return nil, tin, tout, profileID, pv, err
	}
	s.publish(doc.ProjectID, events.Event{Type: "review.completed", DocumentID: doc.ID.String(), Rev: doc.Rev, JobID: job.ID.String(), Kind: pl.Group})
	return map[string]any{"findings": len(candidates), "group": pl.Group}, tin, tout, profileID, pv, nil
}

// ---------- art prompts ----------

func (s *Service) runArtPrompts(ctx context.Context, job entity.AIJob) (res any, tin, tout int, profileID *uuid.UUID, pv string, err error) {
	meter := s.newRunMeter(job, entity.PurposeArt)
	defer func() {
		tin, tout = meter.totals()
		meter.flush()
	}()
	if job.ProjectID == nil {
		return nil, 0, 0, nil, "", fmt.Errorf("art_prompt job is missing project_id")
	}
	projectID := *job.ProjectID
	var pl struct {
		EntityIDs []string `json:"entity_ids"`
		AssetType string   `json:"asset_type"`
	}
	_ = json.Unmarshal(job.Payload, &pl)
	meter.setProject(projectID)
	var projectName, projectKind string
	var rawSettings []byte
	err = s.pool.QueryRow(ctx, `SELECT name, kind, settings FROM projects WHERE id = $1 AND deleted_at IS NULL`, projectID).
		Scan(&projectName, &projectKind, &rawSettings)
	if err != nil {
		return nil, 0, 0, nil, "", err
	}
	settings := entity.ParseSettings(rawSettings)
	spec := s.projectSpec(projectKind)
	assetLabel := ""
	for _, at := range spec.AssetTypes {
		if at.Type == pl.AssetType {
			assetLabel = at.Label
			break
		}
	}
	if assetLabel == "" {
		return nil, 0, 0, nil, "", fmt.Errorf("invalid asset type %q", pl.AssetType)
	}
	var ids []uuid.UUID
	wanted := map[uuid.UUID]bool{}
	for _, raw := range pl.EntityIDs {
		if id, e := uuid.Parse(raw); e == nil {
			ids = append(ids, id)
			wanted[id] = true
		}
	}
	if len(ids) == 0 {
		return nil, 0, 0, nil, "", fmt.Errorf("art_prompt job has no valid entities")
	}
	profile, apiKey, release, err := s.resolveProfileSlot(ctx, entity.PurposeArt)
	if err != nil {
		return nil, 0, 0, nil, "", err
	}
	defer release()
	profileID = &profile.ID
	meter.setProfile(profile)
	if err = s.checkQuota(ctx, projectID, settings); err != nil {
		return nil, 0, 0, profileID, "", err
	}
	entities, err := s.store.loadEntities(ctx, projectID)
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	var picked []entity.Entity
	for _, e := range entities {
		if wanted[e.ID] {
			picked = append(picked, e)
		}
	}
	if len(picked) == 0 {
		return nil, 0, 0, profileID, "", fmt.Errorf("selected entities no longer exist")
	}
	anchor := strings.TrimSpace(settings.ArtStyleAnchor)
	anchorPrompt := anchor
	if anchorPrompt == "" {
		anchorPrompt = "（未设置，按常规高质量插画风格）"
	}
	prompt, pv, err := s.renderSystem("art_prompt", map[string]any{
		"ProjectKind": projectKind, "AssetType": pl.AssetType, "AssetLabel": assetLabel, "StyleAnchor": anchorPrompt,
	})
	if err != nil {
		return nil, 0, 0, profileID, "", err
	}
	maxOut := minInt(profile.Capabilities.MaxOutput, 4096)
	cards := strings.TrimSpace(entityCards(spec, picked, true))
	ctxIn := ContextInput{
		ReserveTokens: EstimateTokens(prompt),
		MaxContext:    profile.Capabilities.MaxContext, MaxOutput: maxOut,
		Global:      "项目：" + projectName + "（" + projectKind + "）；画风锚点：" + anchorPrompt,
		TargetLabel: "待生成提示词的实体卡", Target: cards,
	}
	buildCtx := func(target string) (string, error) {
		in := ctxIn
		in.Target = target
		return AssembleContext(in)
	}
	ctxText, aerr := buildCtx(cards)
	if aerr != nil {
		if errors.Is(aerr, ErrContextTooLong) {
			trimmed, terr := FitTargetToContext(ctxIn)
			if terr != nil {
				aerr = terr
			} else {
				ctxText, aerr = buildCtx(trimmed)
			}
		}
		if aerr != nil {
			err = aerr
			return nil, 0, 0, profileID, pv, err
		}
	}
	raw, usage, cerr := s.completeJSON(ctx, profile, apiKey, ChatRequest{
		BaseURL: profile.BaseURL, APIKey: apiKey, Model: profile.Model,
		Messages:    []Message{{Role: "system", Content: prompt}, {Role: "user", Content: ctxText}},
		Temperature: 0.4, MaxTokens: maxOut,
	}, "art_prompts")
	meter.add(usage)
	if cerr != nil {
		err = cerr
		return nil, 0, 0, profileID, pv, err
	}
	var parsed struct {
		Prompts []struct {
			EntityID       string         `json:"entity_id"`
			Title          string         `json:"title"`
			PromptZH       string         `json:"prompt_zh"`
			PromptEN       string         `json:"prompt_en"`
			NegativePrompt string         `json:"negative_prompt"`
			Params         map[string]any `json:"params"`
		} `json:"prompts"`
	}
	if err = json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, tin, tout, profileID, pv, err
	}
	nameByID := map[uuid.UUID]string{}
	for _, e := range picked {
		nameByID[e.ID] = e.Name
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, tin, tout, profileID, pv, err
	}
	defer tx.Rollback(ctx)
	inserted := 0
	seenEntities := map[uuid.UUID]bool{}
	for _, p := range parsed.Prompts {
		eid, e := uuid.Parse(strings.TrimSpace(p.EntityID))
		if e != nil || !wanted[eid] || seenEntities[eid] {
			continue
		}
		name, ok := nameByID[eid]
		if !ok {
			continue
		}
		seenEntities[eid] = true
		title := trimRunes(strings.TrimSpace(p.Title), 160)
		if title == "" {
			title = name + " · " + assetLabel
		}
		promptZH := strings.TrimSpace(p.PromptZH)
		if anchor != "" && promptZH != "" && !strings.HasPrefix(promptZH, anchor) {
			promptZH = anchor + "。" + promptZH
		}
		params := p.Params
		if params == nil {
			params = map[string]any{}
		}
		paramsJSON, _ := json.Marshal(params)
		if _, err = tx.Exec(ctx, `DELETE FROM asset_prompts WHERE project_id = $1 AND entity_id = $2 AND asset_type = $3 AND status IN ('draft','ready')`,
			projectID, eid, pl.AssetType); err != nil {
			return nil, tin, tout, profileID, pv, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO asset_prompts
				(project_id, entity_id, asset_type, title, prompt_zh, prompt_en, negative_prompt, params, status)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'ready')`,
			projectID, eid, pl.AssetType, title, promptZH, strings.TrimSpace(p.PromptEN),
			strings.TrimSpace(p.NegativePrompt), paramsJSON); err != nil {
			return nil, tin, tout, profileID, pv, err
		}
		inserted++
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, tin, tout, profileID, pv, err
	}
	s.publish(projectID, events.Event{Type: "art_prompts.completed", JobID: job.ID.String()})
	return map[string]any{"prompts": inserted}, tin, tout, profileID, pv, nil
}
