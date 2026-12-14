// Package editor defines the block document schema shared by the API, the
// derivation pipeline and AI prompts.
package editor

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Document schema version stored on the root node.
const DocumentVersion = 1

// BlockType constants mirror the TipTap node names.
const (
	TypeParagraph    = "paragraph"
	TypeSceneHeading = "scene_heading"
	TypeDialogue     = "dialogue"
	TypeNarration    = "narration"
	TypeStage        = "stage"
	TypeChoice       = "choice"
	TypeChoiceOption = "choice_option"
	TypeNote         = "note"
	TypeDivider      = "divider"
)

type docNode struct {
	Type    string           `json:"type"`
	Version int              `json:"version,omitempty"`
	Attrs   map[string]any   `json:"attrs,omitempty"`
	Content []*docNode       `json:"content,omitempty"`
	Text    string           `json:"text,omitempty"`
	Marks   []map[string]any `json:"marks,omitempty"`
}

// MarshalJSON keeps "content" for block nodes (even when empty) while inline
// text nodes omit it, matching the TipTap JSON shape.
func (n *docNode) MarshalJSON() ([]byte, error) {
	type alias struct {
		Type    string           `json:"type"`
		Version int              `json:"version,omitempty"`
		Attrs   map[string]any   `json:"attrs,omitempty"`
		Content *[]*docNode      `json:"content,omitempty"`
		Text    string           `json:"text,omitempty"`
		Marks   []map[string]any `json:"marks,omitempty"`
	}
	a := alias{Type: n.Type, Version: n.Version, Attrs: n.Attrs, Text: n.Text, Marks: n.Marks}
	if n.Content != nil {
		a.Content = &n.Content
	}
	return json.Marshal(a)
}

// Block is one derived row of document_blocks.
type Block struct {
	BlockID          string
	Ord              int
	Type             string
	Text             string
	SpeakerName      string
	TargetDocumentID string
	Condition        string
	HasCondition     bool
}

// Parsed is the normalized form of a document content payload.
type Parsed struct {
	Content json.RawMessage
	Blocks  []Block
	Text    string
	Hash    string
}

// NewBlockID returns a fresh stable block identifier.
func NewBlockID() string {
	return "b_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
}

// ParseContent normalizes a document JSON payload: it assigns block IDs where
// missing, derives document_blocks, serializes plain text and hashes the
// canonical JSON.
func ParseContent(raw []byte) (*Parsed, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		raw = []byte(`{"type":"doc","content":[]}`)
	}
	var root docNode
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("invalid document JSON: %w", err)
	}
	if root.Type == "" {
		root.Type = "doc"
	}
	if root.Type != "doc" {
		return nil, fmt.Errorf("document root must have type \"doc\"")
	}
	if root.Version == 0 {
		root.Version = DocumentVersion
	}
	if root.Content == nil {
		root.Content = []*docNode{}
	}
	for _, n := range root.Content {
		if n != nil && n.Content == nil && n.Type != "divider" && n.Type != "image" && n.Type != TypeChoice {
			n.Content = []*docNode{}
		}
	}

	blocks := make([]Block, 0, len(root.Content))
	seenIDs := make(map[string]bool, len(root.Content))
	ord := 0
	var lines []string
	for _, n := range root.Content {
		if n == nil || n.Type == "" {
			continue
		}
		ensureBlockID(n, seenIDs)
		switch n.Type {
		case TypeChoice:
			blocks = append(blocks, Block{BlockID: blockID(n), Ord: ord, Type: TypeChoice})
			ord++
			for _, opt := range n.Content {
				if opt == nil {
					continue
				}
				text := strings.TrimSpace(nodeText(opt))
				target := attrString(opt.Attrs, "target_document_id")
				if target == "" {
					target = attrString(opt.Attrs, "target")
				}
				cond := attrString(opt.Attrs, "condition")
				blocks = append(blocks, Block{
					BlockID:          blockID(opt),
					Ord:              ord,
					Type:             opt.Type,
					Text:             text,
					TargetDocumentID: strings.TrimSpace(target),
					Condition:        strings.TrimSpace(cond),
					HasCondition:     strings.TrimSpace(cond) != "",
				})
				ord++
				if text != "" {
					lines = append(lines, text)
				}
			}
		default:
			text := strings.TrimSpace(nodeText(n))
			line := text
			speaker := ""
			if n.Type == TypeDialogue {
				speaker = strings.TrimSpace(attrString(n.Attrs, "speaker"))
				if speaker != "" {
					line = speaker + "：" + text
				}
			}
			blocks = append(blocks, Block{
				BlockID:     blockID(n),
				Ord:         ord,
				Type:        n.Type,
				Text:        text,
				SpeakerName: speaker,
			})
			ord++
			if line != "" {
				lines = append(lines, line)
			}
		}
	}

	normalized, err := json.Marshal(&root)
	if err != nil {
		return nil, fmt.Errorf("encode document JSON: %w", err)
	}
	sum := sha256.Sum256(normalized)
	return &Parsed{
		Content: normalized,
		Blocks:  blocks,
		Text:    strings.Join(lines, "\n"),
		Hash:    hex.EncodeToString(sum[:]),
	}, nil
}

// SemanticHash hashes a document JSON with block_id attributes removed and
// empty block content normalized, so content equality is independent of newly
// generated block identifiers.
func SemanticHash(raw []byte) (string, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return "", nil
	}
	var root docNode
	if err := json.Unmarshal(raw, &root); err != nil {
		return "", err
	}
	if root.Type == "" {
		root.Type = "doc"
	}
	if root.Type != "doc" {
		return "", fmt.Errorf("document root must have type \"doc\"")
	}
	if root.Version == 0 {
		root.Version = DocumentVersion
	}
	normalizeForSemantic(&root)
	b, err := json.Marshal(&root)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func normalizeForSemantic(n *docNode) {
	if n == nil {
		return
	}
	if n.Attrs != nil {
		delete(n.Attrs, "block_id")
		if len(n.Attrs) == 0 {
			n.Attrs = nil
		}
	}
	switch n.Type {
	case "text", "hard_break", "divider", "image":
	default:
		if n.Content == nil {
			n.Content = []*docNode{}
		}
	}
	for _, c := range n.Content {
		normalizeForSemantic(c)
	}
}

// EnsureBlockIDs returns a copy of raw with every missing block ID filled in.
func EnsureBlockIDs(raw []byte) (json.RawMessage, error) {
	parsed, err := ParseContent(raw)
	if err != nil {
		return nil, err
	}
	return parsed.Content, nil
}

// ensureBlockID assigns a stable block id and makes ids unique inside the
// document, so copy-pasted blocks can never collide on the derived
// document_blocks primary key. seen carries the ids already claimed by this
// document.
func ensureBlockID(n *docNode, seen map[string]bool) {
	if n.Attrs == nil {
		n.Attrs = map[string]any{}
	}
	id, _ := n.Attrs["block_id"].(string)
	id = strings.TrimSpace(id)
	if id == "" || seen[id] {
		for {
			id = NewBlockID()
			if !seen[id] {
				break
			}
		}
	}
	n.Attrs["block_id"] = id
	seen[id] = true
	if n.Type == TypeChoice {
		for _, opt := range n.Content {
			if opt != nil {
				ensureBlockID(opt, seen)
			}
		}
	}
}

func blockID(n *docNode) string {
	v, _ := n.Attrs["block_id"].(string)
	return v
}

func attrString(attrs map[string]any, key string) string {
	if attrs == nil {
		return ""
	}
	v, _ := attrs[key].(string)
	return v
}

func nodeText(n *docNode) string {
	if n == nil {
		return ""
	}
	switch n.Type {
	case "text":
		return n.Text
	case "hard_break":
		return "\n"
	case "image":
		return attrString(n.Attrs, "alt")
	}
	if n.Type == "table_row" {
		parts := make([]string, 0, len(n.Content))
		for _, c := range n.Content {
			parts = append(parts, nodeText(c))
		}
		return strings.Join(parts, "\t")
	}
	sep := ""
	switch n.Type {
	case "table":
		sep = "\n"
	case "bullet_list", "ordered_list":
		sep = "\n"
	}
	if sep == "" {
		var b strings.Builder
		for _, c := range n.Content {
			b.WriteString(nodeText(c))
		}
		return b.String()
	}
	parts := make([]string, 0, len(n.Content))
	for _, c := range n.Content {
		if t := nodeText(c); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, sep)
}

// AttrString exposes attrs lookup for other packages parsing raw content.
func AttrString(attrs map[string]any, key string) string { return attrString(attrs, key) }

// RandomToken returns n random bytes encoded as hex, used for file names.
func RandomToken(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	return hex.EncodeToString(buf)
}
