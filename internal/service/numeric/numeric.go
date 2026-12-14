// Package numeric parses typed numeric sheets from document JSON and validates
// formulas, types, duplicate keys and outlier values without calling a model.
package numeric

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/great-magician-01/bard/internal/entity"
)

// Column is one typed table column.
type Column struct {
	Key   string
	Label string
	Type  string // text, number, formula, enum
	Unit  string
}

// Row is one data row (the header row is skipped).
type Row struct {
	Index int
	Cells map[string]string
}

// Table is one parsed sheet.
type Table struct {
	BlockID string
	Key     string
	Title   string
	Columns []Column
	Rows    []Row
}

// ParseTables extracts all table blocks with a column schema from content JSON.
func ParseTables(content json.RawMessage) []Table {
	var root struct {
		Content []map[string]any `json:"content"`
	}
	if err := json.Unmarshal(content, &root); err != nil {
		return nil
	}
	var tables []Table
	for _, node := range root.Content {
		if str(node["type"]) != "table" {
			continue
		}
		attrs, _ := node["attrs"].(map[string]any)
		t := Table{
			BlockID: str(attrs["block_id"]),
			Key:     str(attrs["sheet_key"]),
			Title:   str(attrs["title"]),
		}
		rawCols, _ := attrs["columns"].([]any)
		for _, rc := range rawCols {
			cm, _ := rc.(map[string]any)
			col := Column{
				Key:   strings.TrimSpace(str(cm["key"])),
				Label: strings.TrimSpace(str(cm["label"])),
				Type:  strings.ToLower(strings.TrimSpace(str(cm["type"]))),
				Unit:  strings.TrimSpace(str(cm["unit"])),
			}
			if col.Type == "" {
				col.Type = "text"
			}
			if col.Label == "" {
				col.Label = col.Key
			}
			t.Columns = append(t.Columns, col)
		}
		givenCols, _ := attrs["given_columns"].([]any)
		_ = givenCols
		rows, _ := node["content"].([]any)
		// rows[0] is the header row.
		for ri, rn := range rows {
			if ri == 0 {
				continue
			}
			rm, _ := rn.(map[string]any)
			cells, _ := rm["content"].([]any)
			row := Row{Index: ri, Cells: map[string]string{}}
			for ci, col := range t.Columns {
				if ci < len(cells) {
					cellMap, _ := cells[ci].(map[string]any)
					row.Cells[col.Key] = strings.TrimSpace(cellText(cellMap))
				} else {
					row.Cells[col.Key] = ""
				}
			}
			// Skip completely empty rows.
			empty := true
			for _, v := range row.Cells {
				if v != "" {
					empty = false
					break
				}
			}
			if !empty {
				t.Rows = append(t.Rows, row)
			}
		}
		tables = append(tables, t)
	}
	return tables
}

func cellText(cell map[string]any) string {
	var walk func(v any) string
	walk = func(v any) string {
		switch x := v.(type) {
		case string:
			return x
		case []any:
			var b strings.Builder
			for _, item := range x {
				b.WriteString(walk(item))
			}
			return b.String()
		case map[string]any:
			if t := str(x["type"]); t == "text" {
				return str(x["text"])
			}
			return walk(x["content"])
		}
		return ""
	}
	return walk(cell["content"])
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func validColumnType(t string) bool {
	switch t {
	case "text", "number", "formula", "enum":
		return true
	}
	return false
}

func rowLabel(t Table, r Row) string {
	if len(t.Columns) > 0 {
		if v := strings.TrimSpace(r.Cells[t.Columns[0].Key]); v != "" {
			return v
		}
	}
	return fmt.Sprintf("第 %d 行", r.Index)
}

// ValidateTables returns rule findings for every table issue.
func ValidateTables(tables []Table) []entity.FindingCandidate {
	var out []entity.FindingCandidate
	add := func(table Table, severity, title, message, quote string) {
		out = append(out, entity.FindingCandidate{
			Category: "numeric",
			Severity: severity,
			BlockID:  table.BlockID,
			Quote:    quote,
			Title:    title,
			Message:  message,
		})
	}
	seen := map[string]bool{}
	addOnce := func(table Table, severity, title, message, quote string) {
		key := title + "|" + message
		if seen[key] {
			return
		}
		seen[key] = true
		add(table, severity, title, message, quote)
	}

	for _, table := range tables {
		if len(table.Columns) == 0 {
			addOnce(table, entity.SeverityError, "数值表缺少列定义", fmt.Sprintf("数值表「%s」没有定义列类型。", fallback(table.Title, table.Key)), "")
			continue
		}
		colByKey := map[string]Column{}
		lowerCols := map[string]Column{}
		dups := map[string]bool{}
		for _, c := range table.Columns {
			key := strings.ToLower(c.Key)
			if c.Key == "" {
				addOnce(table, entity.SeverityError, "列 key 为空", fmt.Sprintf("数值表「%s」存在没有 key 的列。", fallback(table.Title, table.Key)), "")
				continue
			}
			if _, ok := lowerCols[key]; ok {
				dups[c.Key] = true
			}
			lowerCols[key] = c
			colByKey[c.Key] = c
			if !validColumnType(c.Type) {
				addOnce(table, entity.SeverityError, "列类型无效", fmt.Sprintf("列「%s」的类型「%s」不受支持。", c.Label, c.Type), "")
			}
		}
		for key := range dups {
			addOnce(table, entity.SeverityError, "列 key 重复", fmt.Sprintf("列 key「%s」重复定义。", key), "")
		}

		// Row-level checks.
		keySeen := map[string]bool{}
		formulaDeps := map[string]map[string]bool{}
		numbers := map[string][]struct {
			label string
			value float64
		}{}
		if len(table.Columns) > 0 {
			firstKey := table.Columns[0].Key
			for _, row := range table.Rows {
				if v := strings.TrimSpace(row.Cells[firstKey]); v != "" {
					if keySeen[v] {
						addOnce(table, entity.SeverityError, "重复行 key", fmt.Sprintf("行「%s」的 key 重复。", v), v)
					}
					keySeen[v] = true
				}
			}
		}
		for _, row := range table.Rows {
			label := rowLabel(table, row)
			for _, col := range table.Columns {
				cell := strings.TrimSpace(row.Cells[col.Key])
				if cell == "" {
					continue
				}
				switch col.Type {
				case "number":
					v, err := parseNumber(cell, col.Unit)
					if err != nil {
						addOnce(table, entity.SeverityError, "数值类型不匹配",
							fmt.Sprintf("行「%s」· %s 的值「%s」不是数字。", label, col.Label, cell), cell)
						continue
					}
					numbers[col.Key] = append(numbers[col.Key], struct {
						label string
						value float64
					}{label, v})
				case "formula":
					expr := strings.TrimSpace(strings.TrimPrefix(cell, "="))
					if expr == "" {
						continue
					}
					idents, err := parseFormula(expr)
					if err != nil {
						addOnce(table, entity.SeverityError, "公式语法错误",
							fmt.Sprintf("行「%s」· %s 的公式「%s」无法解析。", label, col.Label, expr), cell)
						continue
					}
					deps := map[string]bool{}
					for _, id := range idents {
						ref, ok := lowerCols[strings.ToLower(id)]
						if !ok {
							addOnce(table, entity.SeverityError, "公式引用了不存在的列",
								fmt.Sprintf("行「%s」· %s 的公式引用了不存在的列「%s」。", label, col.Label, id), cell)
							continue
						}
						if ref.Type == "text" || ref.Type == "enum" {
							addOnce(table, entity.SeverityError, "公式类型不匹配",
								fmt.Sprintf("行「%s」· %s 的公式引用了非数值列「%s」。", label, col.Label, ref.Label), cell)
							continue
						}
						if ref.Type == "formula" {
							deps[strings.ToLower(ref.Key)] = true
						}
					}
					formulaDeps[strings.ToLower(col.Key)] = deps
				case "text", "enum":
				default:
				}
			}
		}

		// Formula cycles among formula columns.
		for _, cycle := range findCycles(formulaDeps) {
			labels := make([]string, 0, len(cycle))
			for _, key := range cycle {
				if c, ok := lowerCols[key]; ok {
					labels = append(labels, c.Label)
				} else {
					labels = append(labels, key)
				}
			}
			addOnce(table, entity.SeverityError, "公式循环引用",
				fmt.Sprintf("公式列「%s」存在循环引用。", strings.Join(labels, "」「")), "")
		}

		// Outlier detection per number column.
		for _, col := range table.Columns {
			if col.Type != "number" {
				continue
			}
			vals := numbers[col.Key]
			if len(vals) < 3 {
				continue
			}
			var sum float64
			for _, v := range vals {
				sum += v.value
			}
			mean := sum / float64(len(vals))
			var sq float64
			for _, v := range vals {
				d := v.value - mean
				sq += d * d
			}
			std := math.Sqrt(sq / float64(len(vals)))
			if std < 1e-9 {
				continue
			}
			for _, v := range vals {
				z := (v.value - mean) / std
				if math.Abs(z) < 1.5 {
					continue
				}
				direction := "高于"
				if z < 0 {
					direction = "低于"
				}
				raw := rowText(table, v.label, col.Key)
				addOnce(table, entity.SeverityInfo, "数值离群",
					fmt.Sprintf("行「%s」· %s %s，%s同列均值 %.1f 个标准差。", v.label, col.Label, raw, direction, math.Abs(z)), raw)
			}
		}
	}
	return out
}

func rowText(t Table, label, colKey string) string {
	for _, r := range t.Rows {
		if rowLabel(t, r) == label {
			return strings.TrimSpace(r.Cells[colKey])
		}
	}
	return ""
}

func fallback(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func parseNumber(cell, unit string) (float64, error) {
	s := strings.TrimSpace(cell)
	if unit != "" && strings.HasSuffix(s, unit) {
		s = strings.TrimSpace(strings.TrimSuffix(s, unit))
	}
	s = strings.TrimSuffix(s, "%")
	return strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
}

// findCycles reports each strongly connected formula component with a cycle.
func findCycles(deps map[string]map[string]bool) [][]string {
	state := map[string]int{}
	var stack []string
	pos := map[string]int{}
	seen := map[string]bool{}
	var out [][]string
	var dfs func(string)
	dfs = func(n string) {
		state[n] = 1
		pos[n] = len(stack)
		stack = append(stack, n)
		for next := range deps[n] {
			if _, ok := deps[next]; !ok {
				continue
			}
			switch state[next] {
			case 0:
				dfs(next)
			case 1:
				cycle := append([]string{}, stack[pos[next]:]...)
				key := strings.Join(cycle, ",")
				if !seen[key] {
					seen[key] = true
					out = append(out, cycle)
				}
			}
		}
		stack = stack[:len(stack)-1]
		delete(pos, n)
		state[n] = 2
	}
	for n := range deps {
		if state[n] == 0 {
			dfs(n)
		}
	}
	return out
}

// ---- formula expression parser ----

type formulaToken struct {
	kind string // number, ident, op
	text string
}

func tokenizeFormula(s string) ([]formulaToken, error) {
	var tokens []formulaToken
	runes := []rune(s)
	for i := 0; i < len(runes); {
		r := runes[i]
		switch {
		case unicode.IsSpace(r):
			i++
		case unicode.IsDigit(r) || (r == '.' && i+1 < len(runes) && unicode.IsDigit(runes[i+1])):
			j := i
			for j < len(runes) && (unicode.IsDigit(runes[j]) || runes[j] == '.') {
				j++
			}
			tokens = append(tokens, formulaToken{"number", string(runes[i:j])})
			i = j
		case unicode.IsLetter(r) || r == '_':
			j := i
			for j < len(runes) && (unicode.IsLetter(runes[j]) || unicode.IsDigit(runes[j]) || runes[j] == '_') {
				j++
			}
			tokens = append(tokens, formulaToken{"ident", string(runes[i:j])})
			i = j
		case strings.ContainsRune("+-*/().", r):
			tokens = append(tokens, formulaToken{"op", string(r)})
			i++
		default:
			return nil, fmt.Errorf("unexpected character %q", r)
		}
	}
	return tokens, nil
}

var formulaIdentRe = regexp.MustCompile("^[\\p{L}_][\\p{L}\\p{N}_]*$")

func parseFormula(s string) ([]string, error) {
	tokens, err := tokenizeFormula(s)
	if err != nil {
		return nil, err
	}
	if len(tokens) == 0 {
		return nil, fmt.Errorf("empty formula")
	}
	p := &exprParser{tokens: tokens}
	if err := p.parseExpr(); err != nil {
		return nil, err
	}
	if p.pos != len(p.tokens) {
		return nil, fmt.Errorf("unexpected token %q", p.tokens[p.pos].text)
	}
	out := make([]string, 0, len(p.idents))
	for id := range p.idents {
		out = append(out, id)
	}
	return out, nil
}

type exprParser struct {
	tokens []formulaToken
	pos    int
	idents map[string]bool
}

func (p *exprParser) peek() *formulaToken {
	if p.pos >= len(p.tokens) {
		return nil
	}
	return &p.tokens[p.pos]
}

func (p *exprParser) parseExpr() error {
	if err := p.parseTerm(); err != nil {
		return err
	}
	for {
		t := p.peek()
		if t == nil || t.kind != "op" || (t.text != "+" && t.text != "-") {
			return nil
		}
		p.pos++
		if err := p.parseTerm(); err != nil {
			return err
		}
	}
}

func (p *exprParser) parseTerm() error {
	if err := p.parseFactor(); err != nil {
		return err
	}
	for {
		t := p.peek()
		if t == nil || t.kind != "op" || (t.text != "*" && t.text != "/") {
			return nil
		}
		p.pos++
		if err := p.parseFactor(); err != nil {
			return err
		}
	}
}

func (p *exprParser) parseFactor() error {
	t := p.peek()
	if t == nil {
		return fmt.Errorf("unexpected end of formula")
	}
	switch {
	case t.kind == "number":
		if _, err := strconv.ParseFloat(t.text, 64); err != nil {
			return err
		}
		p.pos++
		return nil
	case t.kind == "ident" && formulaIdentRe.MatchString(t.text):
		if p.idents == nil {
			p.idents = map[string]bool{}
		}
		p.idents[t.text] = true
		p.pos++
		return nil
	case t.kind == "op" && (t.text == "+" || t.text == "-"):
		p.pos++
		return p.parseFactor()
	case t.kind == "op" && t.text == "(":
		p.pos++
		if err := p.parseExpr(); err != nil {
			return err
		}
		close := p.peek()
		if close == nil || close.kind != "op" || close.text != ")" {
			return fmt.Errorf("missing closing parenthesis")
		}
		p.pos++
		return nil
	}
	return fmt.Errorf("unexpected token %q", t.text)
}
