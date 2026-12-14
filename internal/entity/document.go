package entity

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

const (
	AnalysisIdle    = "idle"
	AnalysisQueued  = "queued"
	AnalysisRunning = "running"
	AnalysisFailed  = "failed"

	RevisionUser    = "user"
	RevisionAI      = "ai"
	RevisionRestore = "restore"
)

// Document is one typed tree node with its block content.
type Document struct {
	ID            uuid.UUID
	ProjectID     uuid.UUID
	ParentID      *uuid.UUID
	Kind          string
	Title         string
	SortKey       string
	Path          string
	Content       json.RawMessage
	ContentText   string
	ContentHash   string
	WordCount     int
	Meta          json.RawMessage
	CurrentRev    int
	AnalyzedRev   int
	AnalysisState string
	DeletedAt     *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Revision is one immutable content snapshot of a document.
type Revision struct {
	ID          uuid.UUID
	DocumentID  uuid.UUID
	Rev         int
	Content     json.RawMessage
	ContentText string
	ContentHash string
	WordCount   int
	Source      string
	Label       *string
	CreatedBy   *uuid.UUID
	CreatedAt   time.Time
}

// Block is one derived row of document_blocks.
type Block struct {
	DocumentID       uuid.UUID
	BlockID          string
	Ord              int
	Type             string
	Text             string
	SpeakerName      string
	SpeakerEntityID  *uuid.UUID
	TargetDocumentID *uuid.UUID
	TargetRaw        string
	Condition        *string
}

// TreeNode is a document with its nested children, served by the tree endpoint.
type TreeNode struct {
	Document
	OpenFindings int
	Children     []*TreeNode
}

// MetaString extracts a string field from a document meta JSON object.
func MetaString(raw json.RawMessage, key string) string {
	m := metaMap(raw)
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

// MetaBool extracts a boolean field from document meta.
func MetaBool(raw json.RawMessage, key string) bool {
	m := metaMap(raw)
	v, _ := m[key].(bool)
	return v
}

// MetaFloat extracts a numeric field from document meta.
func MetaFloat(raw json.RawMessage, key string) (float64, bool) {
	m := metaMap(raw)
	switch v := m[key].(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	}
	return 0, false
}

func metaMap(raw json.RawMessage) map[string]any {
	out := map[string]any{}
	if len(raw) == 0 {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	return out
}
