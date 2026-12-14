package entity

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

const (
	PurposeExtract   = "extract"
	PurposeSummarize = "summarize"
	PurposeReview    = "review"
	PurposeAssist    = "assist"
	PurposeArt       = "art_prompt"

	JobQueued    = "queued"
	JobRunning   = "running"
	JobSucceeded = "succeeded"
	JobFailed    = "failed"
	JobCanceled  = "canceled"

	JobExtract   = "extract"
	JobSummarize = "summarize"
	JobRollup    = "rollup"
	JobReview    = "review"
	JobArt       = "art_prompt"
	JobReindex   = "reindex"

	FindingSourceRule = "rule"
	FindingSourceAI   = "ai"

	SeverityInfo  = "info"
	SeverityWarn  = "warn"
	SeverityError = "error"

	FindingOpen      = "open"
	FindingAccepted  = "accepted"
	FindingDismissed = "dismissed"
	FindingResolved  = "resolved"
	FindingStale     = "stale"
)

// Purposes lists every AI binding purpose.
var Purposes = []string{PurposeExtract, PurposeSummarize, PurposeReview, PurposeAssist, PurposeArt}

// Capabilities is the JSON blob stored in model_profiles.capabilities.
type Capabilities struct {
	Stream      bool `json:"stream"`
	JSONSchema  bool `json:"json_schema"`
	MaxContext  int  `json:"max_context"`
	MaxOutput   int  `json:"max_output"`
	Concurrency int  `json:"concurrency"`
}

// Normalize fills safe defaults for missing capability values.
func (c Capabilities) Normalize() Capabilities {
	if c.MaxContext <= 0 {
		c.MaxContext = 32000
	}
	if c.MaxOutput <= 0 {
		c.MaxOutput = 4096
	}
	if c.Concurrency <= 0 {
		c.Concurrency = 2
	}
	if c.MaxOutput > c.MaxContext/2 {
		c.MaxOutput = c.MaxContext / 2
	}
	return c
}

// ModelProfile is one OpenAI-compatible endpoint configuration.
type ModelProfile struct {
	ID           uuid.UUID
	Name         string
	BaseURL      string
	APIKeyEnc    []byte
	Model        string
	Capabilities Capabilities
	Enabled      bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// AIBinding binds a purpose to a model profile.
type AIBinding struct {
	Purpose   string
	ProfileID uuid.UUID
	UpdatedAt time.Time
}

// AIJob is one row of the PostgreSQL-backed job queue.
type AIJob struct {
	ID             uuid.UUID
	ProjectID      *uuid.UUID
	DocumentID     *uuid.UUID
	Kind           string
	DedupeKey      string
	Payload        json.RawMessage
	Status         string
	Attempts       int
	MaxAttempts    int
	RunAfter       time.Time
	LockedBy       *string
	StartedAt      *time.Time
	FinishedAt     *time.Time
	Result         json.RawMessage
	Error          *string
	TokensIn       int
	TokensOut      int
	ModelProfileID *uuid.UUID
	PromptVersion  string
	RequestedBy    *uuid.UUID
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// AISuggestion is one persisted inline suggestion.
type AISuggestion struct {
	ID             uuid.UUID
	ProjectID      uuid.UUID
	DocumentID     uuid.UUID
	BaseRev        int
	Kind           string
	Selection      json.RawMessage
	Original       string
	Generated      string
	Status         string
	ModelProfileID *uuid.UUID
	PromptVersion  string
	CreatedBy      *uuid.UUID
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// AssetPrompt is one structured art prompt.
type AssetPrompt struct {
	ID             uuid.UUID
	ProjectID      uuid.UUID
	EntityID       *uuid.UUID
	EntityName     string
	AssetType      string
	Title          string
	PromptZH       string
	PromptEN       string
	NegativePrompt string
	Params         map[string]any
	Status         string
	ResultPath     string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// DocumentSummary is one chapter/scene summary.
type DocumentSummary struct {
	DocumentID     uuid.UUID
	ProjectID      uuid.UUID
	Rev            int
	Summary        string
	ModelProfileID *uuid.UUID
	PromptVersion  string
	UpdatedAt      time.Time
}

// ProjectRollup is a volume or book summary.
type ProjectRollup struct {
	ProjectID      uuid.UUID
	Scope          string
	Summary        string
	SourceRev      string
	ModelProfileID *uuid.UUID
	PromptVersion  string
	UpdatedAt      time.Time
}

// UsageRecord is one row of the usage ledger.
type UsageRecord struct {
	ID             int64
	UserID         *uuid.UUID
	ProjectID      *uuid.UUID
	Purpose        string
	ModelProfileID *uuid.UUID
	Model          string
	TokensIn       int
	TokensOut      int
	CostEstimate   float64
	JobID          *uuid.UUID
	Estimated      bool
	CreatedAt      time.Time
}

// UsageTotals is the monthly usage aggregate for a project.
type UsageTotals struct {
	TokensIn  int64   `json:"tokens_in"`
	TokensOut int64   `json:"tokens_out"`
	Cost      float64 `json:"cost"`
	Calls     int64   `json:"calls"`
}

// UsageBreakdown is one grouped usage row.
type UsageBreakdown struct {
	Key       string  `json:"key"`
	TokensIn  int64   `json:"tokens_in"`
	TokensOut int64   `json:"tokens_out"`
	Calls     int64   `json:"calls"`
	Cost      float64 `json:"cost"`
}
