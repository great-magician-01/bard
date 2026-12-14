package numeric

import (
	"encoding/json"
	"strings"
	"testing"
)

func buildTable(t *testing.T, columns any, rows [][]string) json.RawMessage {
	t.Helper()
	var tableRows []any
	header := []any{}
	for _, c := range columns.([]map[string]any) {
		header = append(header, map[string]any{"type": "table_header", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": c["label"]}}}}})
	}
	toRow := func(cells []string) map[string]any {
		var out []any
		for _, cell := range cells {
			out = append(out, map[string]any{"type": "table_cell", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": cell}}}}})
		}
		return map[string]any{"type": "table_row", "content": out}
	}
	tableRows = append(tableRows, map[string]any{"type": "table_row", "content": header})
	for _, r := range rows {
		tableRows = append(tableRows, toRow(r))
	}
	doc := map[string]any{"type": "doc", "content": []any{map[string]any{
		"type":    "table",
		"attrs":   map[string]any{"block_id": "t1", "sheet_key": "skills", "title": "技能", "columns": columns},
		"content": tableRows,
	}}}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func cols() []map[string]any {
	return []map[string]any{
		{"key": "name", "label": "角色", "type": "text"},
		{"key": "hp", "label": "生命", "type": "number"},
		{"key": "atk", "label": "攻击", "type": "number"},
		{"key": "lv", "label": "等级", "type": "number"},
		{"key": "crit", "label": "暴击率", "type": "number", "unit": "%"},
		{"key": "mult", "label": "倍率", "type": "formula"},
		{"key": "cyc1", "label": "循环A", "type": "formula"},
		{"key": "cyc2", "label": "循环B", "type": "formula"},
	}
}

func TestValidTableHasNoIssues(t *testing.T) {
	raw := buildTable(t, cols(), [][]string{
		{"艾琳", "620", "48", "1", "8%", "= atk * 1.2 + lv * 2", "", ""},
		{"柯尔", "980", "72", "1", "12%", "= atk * 1.8 + lv * 3", "", ""},
		{"薇拉", "540", "41", "1", "15%", "= atk * 1.2 + lv * 2", "", ""},
	})
	issues := ValidateTables(ParseTables(raw))
	if len(issues) != 0 {
		t.Fatalf("expected no issues, got %+v", issues)
	}
}

func TestInvalidTableIssues(t *testing.T) {
	raw := buildTable(t, cols(), [][]string{
		{"艾琳", "620", "48", "1", "8%", "= atk * 1.2 + lv * 2", "= cyc2 + 1", "= cyc1 + 1"},
		{"柯尔", "5000", "72", "1", "12%", "= atk * 1.8 + lv * 3", "= cyc2 + 1", "= cyc1 + 1"},
		{"薇拉", "540", "41", "1", "15%", "= matk * 3.2", "= cyc2 + 1", "= cyc1 + 1"},
		{"柯尔", "abc", "1", "1", "5%", "= name * 2", "= cyc2 + 1", "= cyc1 + 1"},
	})
	issues := ValidateTables(ParseTables(raw))
	titles := map[string]bool{}
	for _, is := range issues {
		titles[is.Title] = true
		if is.Category != "numeric" || is.BlockID != "t1" || is.Message == "" {
			t.Fatalf("bad issue shape: %+v", is)
		}
	}
	for _, want := range []string{"数值离群", "公式引用了不存在的列", "公式循环引用", "重复行 key", "数值类型不匹配", "公式类型不匹配"} {
		if !titles[want] {
			t.Errorf("missing issue %q in %+v", want, titles)
		}
	}
	// Percent cells must parse as numbers.
	if titles["数值类型不匹配"] {
		for _, is := range issues {
			if is.Title == "数值类型不匹配" && !strings.Contains(is.Message, "abc") {
				t.Errorf("unexpected numeric mismatch: %+v", is)
			}
		}
	}
}

func TestFormulaParser(t *testing.T) {
	if _, err := parseFormula("atk * (1.8 + lv) / 2"); err != nil {
		t.Fatalf("valid formula rejected: %v", err)
	}
	for _, bad := range []string{"atk *", "(atk + 1", "atk @ 2", ""} {
		if _, err := parseFormula(bad); err == nil {
			t.Errorf("invalid formula %q accepted", bad)
		}
	}
}
