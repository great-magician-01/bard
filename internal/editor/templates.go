package editor

import (
	"encoding/json"

	"github.com/great-magician-01/bard/internal/entity"
)

func textNode(s string) *docNode {
	return &docNode{Type: "text", Text: s}
}

func blockNode(typ string, attrs map[string]any, content ...*docNode) *docNode {
	if attrs == nil {
		attrs = map[string]any{}
	}
	if _, ok := attrs["block_id"].(string); !ok {
		attrs["block_id"] = NewBlockID()
	}
	if content == nil {
		content = []*docNode{}
	}
	return &docNode{Type: typ, Attrs: attrs, Content: content}
}

func paragraph(text string) *docNode {
	if text == "" {
		return blockNode(TypeParagraph, nil)
	}
	return blockNode(TypeParagraph, nil, textNode(text))
}

func heading(level int, text string) *docNode {
	return blockNode("heading", map[string]any{"level": level}, textNode(text))
}

func docOf(nodes ...*docNode) json.RawMessage {
	if nodes == nil {
		nodes = []*docNode{}
	}
	root := &docNode{Type: "doc", Version: DocumentVersion, Content: nodes}
	b, _ := json.Marshal(root)
	return b
}

func cellNode(typ, text string) *docNode {
	attrs := map[string]any{"block_id": NewBlockID()}
	var content []*docNode
	if text == "" {
		content = []*docNode{paragraph("")}
	} else {
		content = []*docNode{blockNode(TypeParagraph, nil, textNode(text))}
	}
	return blockNode(typ, attrs, content...)
}

// numericColumns is the starter schema of a numeric sheet.
func numericColumns() []map[string]any {
	return []map[string]any{
		{"key": "name", "label": "角色", "type": "text", "unit": ""},
		{"key": "hp", "label": "生命", "type": "number", "unit": ""},
		{"key": "atk", "label": "攻击", "type": "number", "unit": ""},
		{"key": "def", "label": "防御", "type": "number", "unit": ""},
		{"key": "spd", "label": "速度", "type": "number", "unit": ""},
		{"key": "crit", "label": "暴击率", "type": "number", "unit": "%"},
	}
}

func numericTable() *docNode {
	cols := numericColumns()
	headerCells := make([]*docNode, 0, len(cols))
	emptyCells := make([]*docNode, 0, len(cols))
	for _, c := range cols {
		headerCells = append(headerCells, cellNode("table_header", c["label"].(string)))
		emptyCells = append(emptyCells, cellNode("table_cell", ""))
	}
	headerRow := blockNode("table_row", nil, headerCells...)
	dataRow := blockNode("table_row", nil, emptyCells...)
	attrs := map[string]any{
		"block_id":  NewBlockID(),
		"sheet_key": "base_stats",
		"title":     "角色基础属性",
		"columns":   cols,
	}
	return blockNode("table", attrs, headerRow, dataRow)
}

// Template returns the default content JSON for a newly created document.
func Template(kind, title string) json.RawMessage {
	switch kind {
	case entity.DocNumeric:
		return docOf(heading(2, "角色基础属性"), numericTable())
	case entity.DocOutline:
		if title == "" {
			title = "大纲"
		}
		li := blockNode("list_item", nil, paragraph(""))
		ul := blockNode("bullet_list", nil, li)
		return docOf(heading(1, title), ul)
	case entity.DocCharacter, entity.DocWorld:
		if title == "" {
			title = "设定"
		}
		return docOf(heading(2, title), paragraph(""))
	case entity.DocScene:
		if title == "" {
			title = "新场景"
		}
		scene := blockNode(TypeSceneHeading, map[string]any{"place": "", "time": "", "atmosphere": ""}, textNode(title))
		return docOf(scene, paragraph(""))
	case entity.DocChapter, entity.DocNote:
		return docOf(paragraph(""))
	case entity.DocVolume, entity.DocPlot:
		return docOf()
	default:
		return docOf(paragraph(""))
	}
}
