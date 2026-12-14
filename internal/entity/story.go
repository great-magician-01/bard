package entity

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

const (
	SourceUser = "user"
	SourceAI   = "ai"

	EntityPending  = "pending"
	EntityActive   = "active"
	EntityMerged   = "merged"
	EntityArchived = "archived"

	FactState     = "state"
	FactEvent     = "event"
	FactRelation  = "relation"
	FactKnowledge = "knowledge"
	FactTrait     = "trait"

	ForeshadowCandidate = "candidate"
	ForeshadowOpen      = "open"
	ForeshadowResolved  = "resolved"
	ForeshadowDropped   = "dropped"
)

// Entity is a structured setting card.
type Entity struct {
	ID               uuid.UUID
	ProjectID        uuid.UUID
	Kind             string
	Name             string
	Aliases          []string
	Summary          string
	Attributes       map[string]any
	Source           string
	Status           string
	Verified         bool
	Confidence       *float64
	MergedIntoID     *uuid.UUID
	OriginDocumentID *uuid.UUID
	CreatedAt        time.Time
	UpdatedAt        time.Time
	// MentionDocs is the number of chapters/scenes that mention the entity.
	MentionDocs int
}

// EntityFact is one observed fact on the entity timeline.
type EntityFact struct {
	ID             uuid.UUID
	ProjectID      uuid.UUID
	EntityID       uuid.UUID
	DocumentID     uuid.UUID
	DocumentTitle  string
	DocumentPath   string
	Rev            int
	BlockID        string
	BlockOrd       int
	FactType       string
	Content        string
	Quote          string
	TargetEntityID *uuid.UUID
	Confidence     *float64
	Verified       bool
	CreatedAt      time.Time
}

// EntityDetail is an entity card joined with timeline, relations and mentions.
type EntityDetail struct {
	Entity
	Facts     []EntityFact
	Relations []EntityRelation
	Mentions  []MentionDoc
}

// EntityRelation is a current relationship between two entities.
type EntityRelation struct {
	ID           uuid.UUID
	ProjectID    uuid.UUID
	FromEntityID uuid.UUID
	FromName     string
	ToEntityID   uuid.UUID
	ToName       string
	Kind         string
	Description  string
	Source       string
	Verified     bool
	DocumentID   *uuid.UUID
	BlockID      string
	Quote        string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// MentionDoc is one document's mention count for an entity.
type MentionDoc struct {
	DocumentID uuid.UUID `json:"document_id"`
	Title      string    `json:"title"`
	Count      int       `json:"count"`
}

// EntityMentionSummary is a row of the "出场表".
type EntityMentionSummary struct {
	EntityID uuid.UUID    `json:"entity_id"`
	Name     string       `json:"name"`
	Kind     string       `json:"kind"`
	Total    int          `json:"total"`
	Docs     []MentionDoc `json:"docs"`
}

// DialogueLine is one dialogue block in the dialogue table.
type DialogueLine struct {
	DocumentID    uuid.UUID `json:"document_id"`
	DocumentTitle string    `json:"title"`
	BlockID       string    `json:"block_id"`
	Text          string    `json:"text"`
	Speaker       string    `json:"speaker"`
	Emotion       string    `json:"emotion"`
	Ord           int       `json:"ord"`
}

// DialogueSummary groups dialogue lines by speaker.
type DialogueSummary struct {
	EntityID *uuid.UUID     `json:"entity_id"`
	Speaker  string         `json:"speaker"`
	Lines    int            `json:"lines"`
	Items    []DialogueLine `json:"items"`
}

// Foreshadowing is one setup/payoff thread.
type Foreshadowing struct {
	ID               uuid.UUID
	ProjectID        uuid.UUID
	Title            string
	Description      string
	Status           string
	Source           string
	Verified         bool
	SetupDocumentID  *uuid.UUID
	SetupTitle       string
	SetupBlockID     string
	SetupQuote       string
	ExpectedPayoff   string
	PayoffDocumentID *uuid.UUID
	PayoffTitle      string
	PayoffBlockID    string
	PayoffQuote      string
	PayoffDetected   bool
	ResolvedAt       *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// SearchDocument is one document search hit.
type SearchDocument struct {
	ID      uuid.UUID `json:"id"`
	Title   string    `json:"title"`
	Kind    string    `json:"kind"`
	Path    string    `json:"path"`
	Snippet string    `json:"snippet"`
}

// SearchEntity is one entity search hit.
type SearchEntity struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Kind    string    `json:"kind"`
	Summary string    `json:"summary"`
}

// SearchResult groups document and entity hits.
type SearchResult struct {
	Documents []SearchDocument `json:"documents"`
	Entities  []SearchEntity   `json:"entities"`
}

// FindingEvidence is one supporting item attached to a review finding.
type FindingEvidence struct {
	Type string `json:"type"` // fact, setting, foreshadow, block, rule
	ID   string `json:"id,omitempty"`
	Note string `json:"note"`
}

// FindingCandidate is a finding produced by a rule check or a model before it
// is persisted with a fingerprint.
type FindingCandidate struct {
	Category   string
	Severity   string
	BlockID    string
	Quote      string
	Title      string
	Message    string
	Suggestion string
	Evidence   []FindingEvidence
}

// Finding is a persisted review finding.
type Finding struct {
	ID          uuid.UUID
	ProjectID   uuid.UUID
	DocumentID  uuid.UUID
	BaseRev     int
	Source      string
	Category    string
	Severity    string
	BlockID     string
	Quote       string
	Title       string
	Message     string
	Evidence    []FindingEvidence
	Suggestion  string
	Fingerprint string
	Status      string
	StatusNote  string
	HandledBy   *uuid.UUID
	HandledAt   *time.Time
	JobID       *uuid.UUID
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// FindingEvidenceJSON marshals evidence, defaulting to an empty array.
func FindingEvidenceJSON(e []FindingEvidence) json.RawMessage {
	if e == nil {
		e = []FindingEvidence{}
	}
	b, _ := json.Marshal(e)
	return b
}
