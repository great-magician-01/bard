// Package mapper turns entity models into the JSON contract served by the API.
// Handlers stay free of presentation decisions.
package mapper

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/great-magician-01/bard/internal/entity"
)

func ts(t time.Time) string { return t.Format(time.RFC3339) }

func tsp(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(time.RFC3339)
	return &s
}

func uuidp(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

func uuidpValue(id uuid.UUID) string { return id.String() }

// UserJSON is the public account representation.
type UserJSON struct {
	ID                 string  `json:"id"`
	Username           string  `json:"username"`
	DisplayName        string  `json:"display_name"`
	Role               string  `json:"role"`
	Status             string  `json:"status"`
	MustChangePassword bool    `json:"must_change_password"`
	ApprovedAt         *string `json:"approved_at"`
	LastLoginAt        *string `json:"last_login_at"`
	CreatedAt          string  `json:"created_at"`
	UpdatedAt          string  `json:"updated_at"`
}

func User(u *entity.User) UserJSON {
	return UserJSON{
		ID: u.ID.String(), Username: u.Username, DisplayName: u.DisplayName, Role: u.Role, Status: u.Status,
		MustChangePassword: u.MustChangePassword, ApprovedAt: tsp(u.ApprovedAt), LastLoginAt: tsp(u.LastLoginAt),
		CreatedAt: ts(u.CreatedAt), UpdatedAt: ts(u.UpdatedAt),
	}
}

func Users(list []entity.User) []UserJSON {
	out := make([]UserJSON, 0, len(list))
	for i := range list {
		out = append(out, User(&list[i]))
	}
	return out
}

// AuditLogJSON is one administrator action row.
type AuditLogJSON struct {
	ID         int64          `json:"id"`
	ActorID    *string        `json:"actor_id"`
	ActorName  string         `json:"actor_name"`
	Action     string         `json:"action"`
	TargetType string         `json:"target_type"`
	TargetID   string         `json:"target_id"`
	Detail     map[string]any `json:"detail"`
	IP         string         `json:"ip"`
	CreatedAt  string         `json:"created_at"`
}

func AuditLog(a *entity.AuditLog) AuditLogJSON {
	detail := a.Detail
	if detail == nil {
		detail = map[string]any{}
	}
	return AuditLogJSON{
		ID: a.ID, ActorID: uuidp(a.ActorID), ActorName: a.ActorName, Action: a.Action,
		TargetType: a.TargetType, TargetID: a.TargetID, Detail: detail, IP: a.IP, CreatedAt: ts(a.CreatedAt),
	}
}

func AuditLogs(list []entity.AuditLog) []AuditLogJSON {
	out := make([]AuditLogJSON, 0, len(list))
	for i := range list {
		out = append(out, AuditLog(&list[i]))
	}
	return out
}

// ModelProfileJSON never exposes the encrypted or plaintext API key.
type ModelProfileJSON struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	BaseURL      string              `json:"base_url"`
	Model        string              `json:"model"`
	Capabilities entity.Capabilities `json:"capabilities"`
	Enabled      bool                `json:"enabled"`
	HasAPIKey    bool                `json:"has_api_key"`
	CreatedAt    string              `json:"created_at"`
	UpdatedAt    string              `json:"updated_at"`
}

func Profile(p *entity.ModelProfile) ModelProfileJSON {
	return ModelProfileJSON{
		ID: p.ID.String(), Name: p.Name, BaseURL: p.BaseURL, Model: p.Model,
		Capabilities: p.Capabilities, Enabled: p.Enabled, HasAPIKey: len(p.APIKeyEnc) > 0,
		CreatedAt: ts(p.CreatedAt), UpdatedAt: ts(p.UpdatedAt),
	}
}

func Profiles(list []entity.ModelProfile) []ModelProfileJSON {
	out := make([]ModelProfileJSON, 0, len(list))
	for i := range list {
		out = append(out, Profile(&list[i]))
	}
	return out
}

// BindingJSON is one purpose -> profile binding.
type BindingJSON struct {
	Purpose   string `json:"purpose"`
	ProfileID string `json:"profile_id"`
	UpdatedAt string `json:"updated_at"`
}

func Bindings(list []entity.AIBinding) []BindingJSON {
	out := make([]BindingJSON, 0, len(list))
	for _, b := range list {
		out = append(out, BindingJSON{Purpose: b.Purpose, ProfileID: b.ProfileID.String(), UpdatedAt: ts(b.UpdatedAt)})
	}
	return out
}

// ProjectJSON is a project with its card stats.
type ProjectJSON struct {
	ID        string                 `json:"id"`
	Name      string                 `json:"name"`
	Kind      string                 `json:"kind"`
	Settings  entity.ProjectSettings `json:"settings"`
	Stats     entity.ProjectStats    `json:"stats"`
	CreatedAt string                 `json:"created_at"`
	UpdatedAt string                 `json:"updated_at"`
}

func Project(p *entity.Project) ProjectJSON {
	return ProjectJSON{
		ID: p.ID.String(), Name: p.Name, Kind: p.Kind, Settings: p.Settings.Normalize(),
		Stats: entity.ProjectStats{DailyGoal: p.Settings.DailyGoal}, CreatedAt: ts(p.CreatedAt), UpdatedAt: ts(p.UpdatedAt),
	}
}

func ProjectItem(item *entity.ProjectListItem) ProjectJSON {
	out := Project(&item.Project)
	out.Stats = item.Stats
	return out
}

func ProjectItems(list []entity.ProjectListItem) []ProjectJSON {
	out := make([]ProjectJSON, 0, len(list))
	for i := range list {
		out = append(out, ProjectItem(&list[i]))
	}
	return out
}

// DocumentJSON is the compact document representation used by trees and meta responses.
type DocumentJSON struct {
	ID            string          `json:"id"`
	ProjectID     string          `json:"project_id"`
	ParentID      *string         `json:"parent_id"`
	Kind          string          `json:"kind"`
	Title         string          `json:"title"`
	SortKey       string          `json:"sort_key"`
	Path          string          `json:"path"`
	WordCount     int             `json:"word_count"`
	Meta          json.RawMessage `json:"meta"`
	CurrentRev    int             `json:"current_rev"`
	AnalyzedRev   int             `json:"analyzed_rev"`
	AnalysisState string          `json:"analysis_state"`
	UpdatedAt     string          `json:"updated_at"`
	CreatedAt     string          `json:"created_at"`
}

// DocumentFullJSON includes the block content.
type DocumentFullJSON struct {
	DocumentJSON
	Content json.RawMessage `json:"content"`
}

func ensureRaw(raw json.RawMessage, fallback string) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return json.RawMessage(fallback)
	}
	return raw
}

func Document(d *entity.Document) DocumentJSON {
	return DocumentJSON{
		ID: d.ID.String(), ProjectID: d.ProjectID.String(), ParentID: uuidp(d.ParentID), Kind: d.Kind, Title: d.Title,
		SortKey: d.SortKey, Path: d.Path, WordCount: d.WordCount, Meta: ensureRaw(d.Meta, "{}"),
		CurrentRev: d.CurrentRev, AnalyzedRev: d.AnalyzedRev, AnalysisState: d.AnalysisState,
		UpdatedAt: ts(d.UpdatedAt), CreatedAt: ts(d.CreatedAt),
	}
}

func DocumentFull(d *entity.Document) DocumentFullJSON {
	return DocumentFullJSON{
		DocumentJSON: Document(d),
		Content:      ensureRaw(d.Content, `{"type":"doc","content":[]}`),
	}
}

// TreeNodeJSON is a document with nested children.
type TreeNodeJSON struct {
	DocumentJSON
	OpenFindings int            `json:"open_findings"`
	DeletedAt    *string        `json:"deleted_at"`
	Children     []TreeNodeJSON `json:"children"`
}

func Tree(nodes []*entity.TreeNode) []TreeNodeJSON {
	out := make([]TreeNodeJSON, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, treeNode(n))
	}
	return out
}

func treeNode(n *entity.TreeNode) TreeNodeJSON {
	children := make([]TreeNodeJSON, 0, len(n.Children))
	for _, c := range n.Children {
		children = append(children, treeNode(c))
	}
	return TreeNodeJSON{DocumentJSON: Document(&n.Document), OpenFindings: n.OpenFindings, DeletedAt: tsp(n.DeletedAt), Children: children}
}

// RevisionJSON is one revision row; Content is only filled for the detail endpoint.
type RevisionJSON struct {
	ID          string          `json:"id"`
	DocumentID  string          `json:"document_id"`
	Rev         int             `json:"rev"`
	Content     json.RawMessage `json:"content,omitempty"`
	ContentText string          `json:"content_text,omitempty"`
	ContentHash string          `json:"content_hash"`
	WordCount   int             `json:"word_count"`
	Source      string          `json:"source"`
	Label       *string         `json:"label"`
	CreatedBy   *string         `json:"created_by"`
	CreatedAt   string          `json:"created_at"`
}

func Revision(r *entity.Revision, withContent bool) RevisionJSON {
	out := RevisionJSON{
		ID: r.ID.String(), DocumentID: r.DocumentID.String(), Rev: r.Rev, ContentHash: r.ContentHash,
		WordCount: r.WordCount, Source: r.Source, Label: r.Label, CreatedBy: uuidp(r.CreatedBy), CreatedAt: ts(r.CreatedAt),
	}
	if withContent {
		out.Content = ensureRaw(r.Content, `{"type":"doc","content":[]}`)
		out.ContentText = r.ContentText
	}
	return out
}

func Revisions(list []entity.Revision) []RevisionJSON {
	out := make([]RevisionJSON, 0, len(list))
	for i := range list {
		out = append(out, Revision(&list[i], false))
	}
	return out
}

// EntityJSON is an entity card summary.
type EntityJSON struct {
	ID               string         `json:"id"`
	ProjectID        string         `json:"project_id"`
	Kind             string         `json:"kind"`
	Name             string         `json:"name"`
	Aliases          []string       `json:"aliases"`
	Summary          string         `json:"summary"`
	Attributes       map[string]any `json:"attributes"`
	Source           string         `json:"source"`
	Status           string         `json:"status"`
	Verified         bool           `json:"verified"`
	Confidence       *float64       `json:"confidence"`
	MergedIntoID     *string        `json:"merged_into_id"`
	OriginDocumentID *string        `json:"origin_document_id"`
	MentionDocs      int            `json:"mention_docs"`
	CreatedAt        string         `json:"created_at"`
	UpdatedAt        string         `json:"updated_at"`
}

func Entity(e *entity.Entity) EntityJSON {
	aliases := e.Aliases
	if aliases == nil {
		aliases = []string{}
	}
	attrs := e.Attributes
	if attrs == nil {
		attrs = map[string]any{}
	}
	return EntityJSON{
		ID: e.ID.String(), ProjectID: e.ProjectID.String(), Kind: e.Kind, Name: e.Name, Aliases: aliases,
		Summary: e.Summary, Attributes: attrs, Source: e.Source, Status: e.Status, Verified: e.Verified,
		Confidence: e.Confidence, MergedIntoID: uuidp(e.MergedIntoID), OriginDocumentID: uuidp(e.OriginDocumentID),
		MentionDocs: e.MentionDocs, CreatedAt: ts(e.CreatedAt), UpdatedAt: ts(e.UpdatedAt),
	}
}

func Entities(list []entity.Entity) []EntityJSON {
	out := make([]EntityJSON, 0, len(list))
	for i := range list {
		out = append(out, Entity(&list[i]))
	}
	return out
}

// EntityFactJSON is one timeline fact.
type EntityFactJSON struct {
	ID             string   `json:"id"`
	EntityID       string   `json:"entity_id"`
	DocumentID     string   `json:"document_id"`
	DocumentTitle  string   `json:"document_title"`
	Rev            int      `json:"rev"`
	BlockID        string   `json:"block_id"`
	BlockOrd       int      `json:"block_ord"`
	FactType       string   `json:"fact_type"`
	Content        string   `json:"content"`
	Quote          string   `json:"quote"`
	TargetEntityID *string  `json:"target_entity_id"`
	Confidence     *float64 `json:"confidence"`
	Verified       bool     `json:"verified"`
	CreatedAt      string   `json:"created_at"`
}

// EntityRelationJSON is one relation row.
type EntityRelationJSON struct {
	ID           string  `json:"id"`
	FromEntityID string  `json:"from_entity_id"`
	FromName     string  `json:"from_name"`
	ToEntityID   string  `json:"to_entity_id"`
	ToName       string  `json:"to_name"`
	Kind         string  `json:"kind"`
	Description  string  `json:"description"`
	Source       string  `json:"source"`
	Verified     bool    `json:"verified"`
	DocumentID   *string `json:"document_id"`
	BlockID      string  `json:"block_id"`
	Quote        string  `json:"quote"`
	CreatedAt    string  `json:"created_at"`
}

// MentionDocJSON is one document mention count.
type MentionDocJSON struct {
	DocumentID string `json:"document_id"`
	Title      string `json:"title"`
	Count      int    `json:"count"`
}

// EntityDetailJSON is an entity card with timeline, relations and mentions.
type EntityDetailJSON struct {
	EntityJSON
	Facts     []EntityFactJSON     `json:"facts"`
	Relations []EntityRelationJSON `json:"relations"`
	Mentions  []MentionDocJSON     `json:"mentions"`
}

func EntityDetail(d *entity.EntityDetail) EntityDetailJSON {
	out := EntityDetailJSON{
		EntityJSON: Entity(&d.Entity),
		Facts:      make([]EntityFactJSON, 0, len(d.Facts)),
		Relations:  make([]EntityRelationJSON, 0, len(d.Relations)),
		Mentions:   make([]MentionDocJSON, 0, len(d.Mentions)),
	}
	for _, f := range d.Facts {
		out.Facts = append(out.Facts, EntityFactJSON{
			ID: f.ID.String(), EntityID: f.EntityID.String(), DocumentID: f.DocumentID.String(),
			DocumentTitle: f.DocumentTitle, Rev: f.Rev, BlockID: f.BlockID, BlockOrd: f.BlockOrd,
			FactType: f.FactType, Content: f.Content, Quote: f.Quote, TargetEntityID: uuidp(f.TargetEntityID),
			Confidence: f.Confidence, Verified: f.Verified, CreatedAt: ts(f.CreatedAt),
		})
	}
	for _, r := range d.Relations {
		out.Relations = append(out.Relations, EntityRelationJSON{
			ID: r.ID.String(), FromEntityID: r.FromEntityID.String(), FromName: r.FromName,
			ToEntityID: r.ToEntityID.String(), ToName: r.ToName, Kind: r.Kind, Description: r.Description,
			Source: r.Source, Verified: r.Verified, DocumentID: uuidp(r.DocumentID), BlockID: r.BlockID,
			Quote: r.Quote, CreatedAt: ts(r.CreatedAt),
		})
	}
	for _, m := range d.Mentions {
		out.Mentions = append(out.Mentions, MentionDocJSON{DocumentID: m.DocumentID.String(), Title: m.Title, Count: m.Count})
	}
	return out
}

// ForeshadowingJSON is one foreshadowing thread contract.
type ForeshadowingJSON struct {
	ID               string  `json:"id"`
	ProjectID        string  `json:"project_id"`
	Title            string  `json:"title"`
	Description      string  `json:"description"`
	Status           string  `json:"status"`
	Source           string  `json:"source"`
	Verified         bool    `json:"verified"`
	SetupDocumentID  *string `json:"setup_document_id"`
	SetupTitle       string  `json:"setup_title"`
	SetupBlockID     string  `json:"setup_block_id"`
	SetupQuote       string  `json:"setup_quote"`
	ExpectedPayoff   string  `json:"expected_payoff"`
	PayoffDocumentID *string `json:"payoff_document_id"`
	PayoffTitle      string  `json:"payoff_title"`
	PayoffBlockID    string  `json:"payoff_block_id"`
	PayoffQuote      string  `json:"payoff_quote"`
	PayoffDetected   bool    `json:"payoff_detected"`
	ResolvedAt       *string `json:"resolved_at"`
	CreatedAt        string  `json:"created_at"`
	UpdatedAt        string  `json:"updated_at"`
}

func Foreshadowing(f *entity.Foreshadowing) ForeshadowingJSON {
	return ForeshadowingJSON{
		ID: f.ID.String(), ProjectID: f.ProjectID.String(), Title: f.Title, Description: f.Description,
		Status: f.Status, Source: f.Source, Verified: f.Verified, SetupDocumentID: uuidp(f.SetupDocumentID),
		SetupTitle: f.SetupTitle, SetupBlockID: f.SetupBlockID, SetupQuote: f.SetupQuote,
		ExpectedPayoff: f.ExpectedPayoff, PayoffDocumentID: uuidp(f.PayoffDocumentID), PayoffTitle: f.PayoffTitle,
		PayoffBlockID: f.PayoffBlockID, PayoffQuote: f.PayoffQuote, PayoffDetected: f.PayoffDetected,
		ResolvedAt: tsp(f.ResolvedAt), CreatedAt: ts(f.CreatedAt), UpdatedAt: ts(f.UpdatedAt),
	}
}

func Foreshadowings(list []entity.Foreshadowing) []ForeshadowingJSON {
	out := make([]ForeshadowingJSON, 0, len(list))
	for i := range list {
		out = append(out, Foreshadowing(&list[i]))
	}
	return out
}

// FindingJSON is one review finding.
type FindingJSON struct {
	ID          string                   `json:"id"`
	ProjectID   string                   `json:"project_id"`
	DocumentID  string                   `json:"document_id"`
	BaseRev     int                      `json:"base_rev"`
	Source      string                   `json:"source"`
	Category    string                   `json:"category"`
	Severity    string                   `json:"severity"`
	BlockID     string                   `json:"block_id"`
	Quote       string                   `json:"quote"`
	Title       string                   `json:"title"`
	Message     string                   `json:"message"`
	Evidence    []entity.FindingEvidence `json:"evidence"`
	Suggestion  string                   `json:"suggestion"`
	Fingerprint string                   `json:"fingerprint"`
	Status      string                   `json:"status"`
	StatusNote  string                   `json:"status_note"`
	HandledBy   *string                  `json:"handled_by"`
	HandledAt   *string                  `json:"handled_at"`
	JobID       *string                  `json:"job_id"`
	CreatedAt   string                   `json:"created_at"`
	UpdatedAt   string                   `json:"updated_at"`
}

func Finding(f *entity.Finding) FindingJSON {
	evidence := f.Evidence
	if evidence == nil {
		evidence = []entity.FindingEvidence{}
	}
	return FindingJSON{
		ID: f.ID.String(), ProjectID: f.ProjectID.String(), DocumentID: f.DocumentID.String(), BaseRev: f.BaseRev,
		Source: f.Source, Category: f.Category, Severity: f.Severity, BlockID: f.BlockID, Quote: f.Quote,
		Title: f.Title, Message: f.Message, Evidence: evidence, Suggestion: f.Suggestion, Fingerprint: f.Fingerprint,
		Status: f.Status, StatusNote: f.StatusNote, HandledBy: uuidp(f.HandledBy), HandledAt: tsp(f.HandledAt),
		JobID: uuidp(f.JobID), CreatedAt: ts(f.CreatedAt), UpdatedAt: ts(f.UpdatedAt),
	}
}

func Findings(list []entity.Finding) []FindingJSON {
	out := make([]FindingJSON, 0, len(list))
	for i := range list {
		out = append(out, Finding(&list[i]))
	}
	return out
}

// JobJSON is one queue job contract.
type JobJSON struct {
	ID            string          `json:"id"`
	ProjectID     *string         `json:"project_id"`
	DocumentID    *string         `json:"document_id"`
	Kind          string          `json:"kind"`
	DedupeKey     string          `json:"dedupe_key"`
	Payload       json.RawMessage `json:"payload"`
	Status        string          `json:"status"`
	Attempts      int             `json:"attempts"`
	MaxAttempts   int             `json:"max_attempts"`
	RunAfter      string          `json:"run_after"`
	StartedAt     *string         `json:"started_at"`
	FinishedAt    *string         `json:"finished_at"`
	Result        json.RawMessage `json:"result"`
	Error         *string         `json:"error"`
	TokensIn      int             `json:"tokens_in"`
	TokensOut     int             `json:"tokens_out"`
	PromptVersion string          `json:"prompt_version"`
	CreatedAt     string          `json:"created_at"`
	UpdatedAt     string          `json:"updated_at"`
}

func Job(j *entity.AIJob) JobJSON {
	return JobJSON{
		ID: j.ID.String(), ProjectID: uuidp(j.ProjectID), DocumentID: uuidp(j.DocumentID), Kind: j.Kind,
		DedupeKey: j.DedupeKey, Payload: ensureRaw(j.Payload, "{}"), Status: j.Status, Attempts: j.Attempts,
		MaxAttempts: j.MaxAttempts, RunAfter: ts(j.RunAfter), StartedAt: tsp(j.StartedAt), FinishedAt: tsp(j.FinishedAt),
		Result: ensureRaw(j.Result, "null"), Error: j.Error, TokensIn: j.TokensIn, TokensOut: j.TokensOut,
		PromptVersion: j.PromptVersion, CreatedAt: ts(j.CreatedAt), UpdatedAt: ts(j.UpdatedAt),
	}
}

// SuggestionJSON is one inline suggestion contract.
type SuggestionJSON struct {
	ID         string          `json:"id"`
	ProjectID  string          `json:"project_id"`
	DocumentID string          `json:"document_id"`
	BaseRev    int             `json:"base_rev"`
	Kind       string          `json:"kind"`
	Selection  json.RawMessage `json:"selection"`
	Original   string          `json:"original"`
	Generated  string          `json:"generated"`
	Status     string          `json:"status"`
	CreatedAt  string          `json:"created_at"`
}

func Suggestion(s *entity.AISuggestion) SuggestionJSON {
	return SuggestionJSON{
		ID: s.ID.String(), ProjectID: s.ProjectID.String(), DocumentID: s.DocumentID.String(), BaseRev: s.BaseRev,
		Kind: s.Kind, Selection: ensureRaw(s.Selection, "{}"), Original: s.Original, Generated: s.Generated,
		Status: s.Status, CreatedAt: ts(s.CreatedAt),
	}
}

func Suggestions(list []entity.AISuggestion) []SuggestionJSON {
	out := make([]SuggestionJSON, 0, len(list))
	for i := range list {
		out = append(out, Suggestion(&list[i]))
	}
	return out
}

// AssetPromptJSON is one art prompt contract.
type AssetPromptJSON struct {
	ID             string         `json:"id"`
	ProjectID      string         `json:"project_id"`
	EntityID       *string        `json:"entity_id"`
	EntityName     string         `json:"entity_name"`
	AssetType      string         `json:"asset_type"`
	Title          string         `json:"title"`
	PromptZH       string         `json:"prompt_zh"`
	PromptEN       string         `json:"prompt_en"`
	NegativePrompt string         `json:"negative_prompt"`
	Params         map[string]any `json:"params"`
	Status         string         `json:"status"`
	ResultPath     string         `json:"result_path"`
	CreatedAt      string         `json:"created_at"`
	UpdatedAt      string         `json:"updated_at"`
}

func AssetPrompt(p *entity.AssetPrompt) AssetPromptJSON {
	params := p.Params
	if params == nil {
		params = map[string]any{}
	}
	return AssetPromptJSON{
		ID: p.ID.String(), ProjectID: p.ProjectID.String(), EntityID: uuidp(p.EntityID), EntityName: p.EntityName,
		AssetType: p.AssetType, Title: p.Title, PromptZH: p.PromptZH, PromptEN: p.PromptEN,
		NegativePrompt: p.NegativePrompt, Params: params, Status: p.Status, ResultPath: p.ResultPath,
		CreatedAt: ts(p.CreatedAt), UpdatedAt: ts(p.UpdatedAt),
	}
}

func AssetPrompts(list []entity.AssetPrompt) []AssetPromptJSON {
	out := make([]AssetPromptJSON, 0, len(list))
	for i := range list {
		out = append(out, AssetPrompt(&list[i]))
	}
	return out
}

// MentionSummaryJSON is one row of the appearance table.
type MentionSummaryJSON struct {
	EntityID string           `json:"entity_id"`
	Name     string           `json:"name"`
	Kind     string           `json:"kind"`
	Total    int              `json:"total"`
	Docs     []MentionDocJSON `json:"docs"`
}

func MentionSummaries(list []entity.EntityMentionSummary) []MentionSummaryJSON {
	out := make([]MentionSummaryJSON, 0, len(list))
	for _, s := range list {
		docs := make([]MentionDocJSON, 0, len(s.Docs))
		for _, d := range s.Docs {
			docs = append(docs, MentionDocJSON{DocumentID: d.DocumentID.String(), Title: d.Title, Count: d.Count})
		}
		out = append(out, MentionSummaryJSON{EntityID: s.EntityID.String(), Name: s.Name, Kind: s.Kind, Total: s.Total, Docs: docs})
	}
	return out
}

// DialogueSummaryJSON is one speaker group in the dialogue table.
type DialogueSummaryJSON struct {
	EntityID *string            `json:"entity_id"`
	Speaker  string             `json:"speaker"`
	Lines    int                `json:"lines"`
	Items    []DialogueLineJSON `json:"items"`
}

// DialogueLineJSON is one dialogue line row.
type DialogueLineJSON struct {
	DocumentID    string `json:"document_id"`
	DocumentTitle string `json:"document_title"`
	BlockID       string `json:"block_id"`
	Text          string `json:"text"`
	Speaker       string `json:"speaker"`
	Emotion       string `json:"emotion"`
	Ord           int    `json:"ord"`
}

func DialogueSummaries(list []entity.DialogueSummary) []DialogueSummaryJSON {
	out := make([]DialogueSummaryJSON, 0, len(list))
	for _, s := range list {
		items := make([]DialogueLineJSON, 0, len(s.Items))
		for _, it := range s.Items {
			items = append(items, DialogueLineJSON{
				DocumentID: it.DocumentID.String(), DocumentTitle: it.DocumentTitle, BlockID: it.BlockID,
				Text: it.Text, Speaker: it.Speaker, Emotion: it.Emotion, Ord: it.Ord,
			})
		}
		out = append(out, DialogueSummaryJSON{EntityID: uuidp(s.EntityID), Speaker: s.Speaker, Lines: s.Lines, Items: items})
	}
	return out
}

// SearchResultJSON is the grouped search payload.
type SearchResultJSON struct {
	Documents []SearchDocumentJSON `json:"documents"`
	Entities  []SearchEntityJSON   `json:"entities"`
}

// SearchDocumentJSON is one document hit.
type SearchDocumentJSON struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	Snippet string `json:"snippet"`
}

// SearchEntityJSON is one entity hit.
type SearchEntityJSON struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
}

func SearchResult(r *entity.SearchResult) SearchResultJSON {
	out := SearchResultJSON{Documents: make([]SearchDocumentJSON, 0, len(r.Documents)), Entities: make([]SearchEntityJSON, 0, len(r.Entities))}
	for _, d := range r.Documents {
		out.Documents = append(out.Documents, SearchDocumentJSON{ID: d.ID.String(), Title: d.Title, Kind: d.Kind, Path: d.Path, Snippet: d.Snippet})
	}
	for _, e := range r.Entities {
		out.Entities = append(out.Entities, SearchEntityJSON{ID: e.ID.String(), Name: e.Name, Kind: e.Kind, Summary: e.Summary})
	}
	return out
}
