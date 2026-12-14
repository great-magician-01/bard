// Package plot validates game-script graphs: reachability, dead ends, exits,
// variable reads/writes, conditions and speaker registration.
package plot

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"github.com/great-magician-01/bard/internal/entity"
)

// Scene is one scene document with computed metadata.
type Scene struct {
	ID            uuid.UUID
	Title         string
	Path          string
	Start         bool
	Ending        bool
	Writes        map[string]bool
	DialogueCount int
}

// Option is one choice_option block with a target.
type Option struct {
	SourceID  uuid.UUID
	BlockID   string
	Label     string
	TargetID  string
	Condition string
}

// Dialogue is one dialogue block.
type Dialogue struct {
	DocumentID uuid.UUID
	BlockID    string
	Speaker    string
}

// Variable is a registered variable entity.
type Variable struct {
	Name string
	Type string // int, float, bool, string
}

// Input is everything needed to validate a game project.
type Input struct {
	Order      []uuid.UUID // scene ids in reading order
	Scenes     []Scene
	Options    []Option
	Dialogues  []Dialogue
	Characters []string
	Variables  []Variable
}

// Candidate is a rule finding tied to a document.
type Candidate struct {
	DocumentID uuid.UUID
	BlockID    string
	Category   string
	Severity   string
	Title      string
	Message    string
	Suggestion string
	Quote      string
}

var assignmentRe = regexp.MustCompile("^\\s*(?:set\\s+)?([\\p{L}_][\\p{L}\\p{N}_]*)\\s*(\\+=|-=|=)\\s*(.+?)\\s*$")

// ParseAssignments extracts variable assignments from a stage block text.
// Supported line forms: "set 艾琳好感 += 2", "柯尔信任 = 1", "飞艇燃料 -= 10".
func ParseAssignments(text string) ([]string, bool) {
	var names []string
	ok := false
	for _, line := range strings.Split(text, "\n") {
		m := assignmentRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		names = append(names, m[1])
		ok = true
	}
	return names, ok
}

// Validate runs all static checks and returns findings per document.
func Validate(in Input) []Candidate {
	var out []Candidate
	add := func(doc uuid.UUID, block, category, severity, title, message string) {
		out = append(out, Candidate{
			DocumentID: doc, BlockID: block, Category: category, Severity: severity, Title: title, Message: message,
		})
	}

	sceneByID := map[uuid.UUID]*Scene{}
	for i := range in.Scenes {
		sc := &in.Scenes[i]
		if sc.Writes == nil {
			sc.Writes = map[string]bool{}
		}
		sceneByID[sc.ID] = sc
	}
	order := make([]uuid.UUID, 0, len(in.Scenes))
	seenScene := map[uuid.UUID]bool{}
	for _, id := range in.Order {
		if _, ok := sceneByID[id]; ok && !seenScene[id] {
			order = append(order, id)
			seenScene[id] = true
		}
	}
	for _, sc := range in.Scenes {
		if !seenScene[sc.ID] {
			order = append(order, sc.ID)
			seenScene[sc.ID] = true
		}
	}
	if len(order) == 0 {
		return nil
	}
	start := uuid.Nil
	for _, id := range order {
		if sceneByID[id].Start {
			start = id
			break
		}
	}
	if start == uuid.Nil {
		start = order[0]
	}

	vars := map[string]string{}
	for _, v := range in.Variables {
		vt := normalizeVarType(v.Type)
		vars[v.Name] = vt
	}
	chars := map[string]bool{}
	for _, c := range in.Characters {
		c = strings.TrimSpace(c)
		if c != "" {
			chars[strings.ToLower(c)] = true
		}
	}

	// Writes per scene (recompute from stage texts if caller did not set them).
	writeScenes := map[string]map[uuid.UUID]bool{}
	for _, sc := range in.Scenes {
		for name := range sc.Writes {
			if writeScenes[name] == nil {
				writeScenes[name] = map[uuid.UUID]bool{}
			}
			writeScenes[name][sc.ID] = true
			if _, defined := vars[name]; !defined {
				add(sc.ID, "", "variable", entity.SeverityWarn, "赋值了未定义的变量",
					fmt.Sprintf("场景「%s」中赋值了未登记的变量「%s」。", sc.Title, name))
			}
		}
	}

	// Graph edges and option checks.
	incoming := map[uuid.UUID]int{}
	outgoing := map[uuid.UUID]int{}
	type edge struct{ from, to uuid.UUID }
	var edges []edge
	reads := map[string]int{}
	for _, opt := range in.Options {
		src, srcOK := sceneByID[opt.SourceID]
		if !srcOK {
			continue
		}
		target := strings.TrimSpace(opt.TargetID)
		if target == "" {
			add(opt.SourceID, opt.BlockID, "branch", entity.SeverityError, "选项没有目标",
				fmt.Sprintf("选项「%s」没有指定目标场景。", fallback(opt.Label, "未命名")))
		} else {
			tid, err := uuid.Parse(target)
			if err != nil {
				add(opt.SourceID, opt.BlockID, "branch", entity.SeverityError, "选项目标不存在",
					fmt.Sprintf("选项「%s」指向的场景不存在或已删除。", fallback(opt.Label, "未命名")))
			} else if _, ok := sceneByID[tid]; !ok {
				add(opt.SourceID, opt.BlockID, "branch", entity.SeverityError, "选项目标不存在",
					fmt.Sprintf("选项「%s」指向的场景不存在或已删除。", fallback(opt.Label, "未命名")))
			} else {
				outgoing[opt.SourceID]++
				if tid != opt.SourceID {
					incoming[tid]++
				}
				edges = append(edges, edge{opt.SourceID, tid})
			}
		}
		_ = src

		cond := strings.TrimSpace(opt.Condition)
		if cond == "" {
			continue
		}
		res := parseCondition(cond)
		if res.err != nil {
			add(opt.SourceID, opt.BlockID, "variable", entity.SeverityError, "条件语法不正确",
				fmt.Sprintf("条件「%s」无法解析。", cond))
			continue
		}
		for _, ident := range res.idents {
			vt, defined := vars[ident]
			if !defined {
				add(opt.SourceID, opt.BlockID, "variable", entity.SeverityError, "条件引用未定义变量",
					fmt.Sprintf("条件「%s」引用了未定义的变量「%s」。", cond, ident))
				continue
			}
			reads[ident]++
			for _, cmp := range res.comparisons {
				if cmp.ident != ident {
					continue
				}
				if !compatible(vt, cmp.literalKind) {
					add(opt.SourceID, opt.BlockID, "variable", entity.SeverityError, "条件类型不匹配",
						fmt.Sprintf("条件「%s」中变量「%s」是%s，不能与「%s」比较。", cond, ident, typeLabel(vt), cmp.literal))
				}
			}
		}
	}

	// Reachability.
	for _, id := range order {
		if id == start {
			continue
		}
		if incoming[id] == 0 {
			add(id, "", "branch", entity.SeverityWarn, "场景不可达",
				fmt.Sprintf("没有任何出口指向「%s」。", sceneByID[id].Title))
		}
	}
	// Dead ends and endings with exits.
	for _, id := range order {
		sc := sceneByID[id]
		switch {
		case !sc.Ending && outgoing[id] == 0:
			add(id, "", "branch", entity.SeverityError, "死路",
				fmt.Sprintf("场景「%s」没有出口，也没有标为结局。", sc.Title))
		case sc.Ending && outgoing[id] > 0:
			add(id, "", "branch", entity.SeverityWarn, "结局仍有出口",
				fmt.Sprintf("结局场景「%s」仍有 %d 个出口。", sc.Title, outgoing[id]))
		}
	}

	// Unregistered speakers (deduplicated per document + speaker).
	type spKey struct {
		doc     uuid.UUID
		speaker string
	}
	seenSpeaker := map[spKey]bool{}
	for _, d := range in.Dialogues {
		speaker := strings.TrimSpace(d.Speaker)
		if speaker == "" {
			continue
		}
		if chars[strings.ToLower(speaker)] {
			continue
		}
		key := spKey{d.DocumentID, strings.ToLower(speaker)}
		if seenSpeaker[key] {
			continue
		}
		seenSpeaker[key] = true
		add(d.DocumentID, d.BlockID, "speaker", entity.SeverityWarn, "台词说话人未登记",
			fmt.Sprintf("台词说话人「%s」未登记。角色设定里没有这个角色。", speaker))
	}

	// Variables written but never read.
	varNames := make([]string, 0, len(vars))
	for name := range vars {
		varNames = append(varNames, name)
	}
	sort.Strings(varNames)
	for _, name := range varNames {
		if len(writeScenes[name]) > 0 && reads[name] == 0 {
			doc := firstWriteScene(order, writeScenes[name])
			add(doc, "", "variable", entity.SeverityWarn, "变量只写不读",
				fmt.Sprintf("变量「%s」在 %d 个场景里赋值，没有任何条件读取它。", name, len(writeScenes[name])))
		}
	}

	// Path-aware "condition variable never assigned before".
	may := map[uuid.UUID]map[string]bool{}
	may[start] = map[string]bool{}
	for name := range sceneByID[start].Writes {
		may[start][name] = true
	}
	for iter := 0; iter < len(order)+1; iter++ {
		changed := false
		for _, e := range edges {
			fromMay := may[e.from]
			if fromMay == nil {
				continue
			}
			if may[e.to] == nil {
				may[e.to] = map[string]bool{}
			}
			for name := range fromMay {
				if !may[e.to][name] {
					may[e.to][name] = true
					changed = true
				}
			}
			for name := range sceneByID[e.to].Writes {
				if !may[e.to][name] {
					may[e.to][name] = true
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
	for _, opt := range in.Options {
		cond := strings.TrimSpace(opt.Condition)
		if cond == "" {
			continue
		}
		if _, ok := sceneByID[opt.SourceID]; !ok {
			continue
		}
		res := parseCondition(cond)
		if res.err != nil {
			continue
		}
		for _, ident := range res.idents {
			if _, defined := vars[ident]; !defined {
				continue
			}
			available := may[opt.SourceID]
			if available != nil && available[ident] {
				continue
			}
			add(opt.SourceID, opt.BlockID, "variable", entity.SeverityWarn, "条件变量此前没有赋值",
				fmt.Sprintf("条件「%s」中的变量「%s」从起点到本场景的路径上没有赋值。", cond, ident))
		}
	}

	return dedupeCandidates(out)
}

func dedupeCandidates(in []Candidate) []Candidate {
	seen := map[string]bool{}
	out := make([]Candidate, 0, len(in))
	for _, c := range in {
		key := fmt.Sprintf("%s|%s|%s|%s|%s", c.DocumentID, c.BlockID, c.Category, c.Title, c.Message)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	return out
}

func firstWriteScene(order []uuid.UUID, writes map[uuid.UUID]bool) uuid.UUID {
	for _, id := range order {
		if writes[id] {
			return id
		}
	}
	for id := range writes {
		return id
	}
	return uuid.Nil
}

func fallback(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func normalizeVarType(t string) string {
	t = strings.ToLower(strings.TrimSpace(t))
	switch {
	case strings.Contains(t, "bool"):
		return "bool"
	case strings.Contains(t, "string"), strings.Contains(t, "text"), t == "str":
		return "string"
	case t == "":
		return "number"
	default:
		return "number"
	}
}

func typeLabel(vt string) string {
	switch vt {
	case "bool":
		return "布尔类型"
	case "string":
		return "文本类型"
	default:
		return "数值类型"
	}
}

func compatible(varType, literalKind string) bool {
	switch varType {
	case "bool":
		return literalKind == "bool"
	case "string":
		return literalKind == "string"
	default:
		return literalKind == "number"
	}
}

// ---- condition parser (lightweight) ----

type comparison struct {
	ident       string
	literalKind string
	literal     string
}

type condResult struct {
	idents      []string
	comparisons []comparison
	err         error
}

type condToken struct {
	kind string // ident, number, string, bool, op
	text string
}

func tokenizeCondition(s string) ([]condToken, error) {
	runes := []rune(s)
	var tokens []condToken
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
			tokens = append(tokens, condToken{"number", string(runes[i:j])})
			i = j
		case r == '"' || r == '\'':
			quote := r
			j := i + 1
			for j < len(runes) && runes[j] != quote {
				j++
			}
			if j >= len(runes) {
				return nil, fmt.Errorf("unterminated string")
			}
			tokens = append(tokens, condToken{"string", string(runes[i+1 : j])})
			i = j + 1
		case unicode.IsLetter(r) || r == '_':
			j := i
			for j < len(runes) && (unicode.IsLetter(runes[j]) || unicode.IsDigit(runes[j]) || runes[j] == '_') {
				j++
			}
			word := string(runes[i:j])
			switch strings.ToLower(word) {
			case "true", "false":
				tokens = append(tokens, condToken{"bool", strings.ToLower(word)})
			case "and", "or", "not":
				tokens = append(tokens, condToken{"op", strings.ToLower(word)})
			default:
				tokens = append(tokens, condToken{"ident", word})
			}
			i = j
		default:
			two := ""
			if i+1 < len(runes) {
				two = string(runes[i : i+2])
			}
			single := string(r)
			switch {
			case two == ">=" || two == "<=" || two == "==" || two == "!=" || two == "&&" || two == "||":
				tokens = append(tokens, condToken{"op", two})
				i += 2
			case r == '≥':
				tokens = append(tokens, condToken{"op", ">="})
				i++
			case r == '≤':
				tokens = append(tokens, condToken{"op", "<="})
				i++
			case r == '≠':
				tokens = append(tokens, condToken{"op", "!="})
				i++
			case strings.Contains("><=!+-*/()", single):
				tokens = append(tokens, condToken{"op", single})
				i++
			default:
				return nil, fmt.Errorf("unexpected character %q", r)
			}
		}
	}
	return tokens, nil
}

func isCompareOp(op string) bool {
	switch op {
	case ">=", "<=", "==", "!=", ">", "<", "=":
		return true
	}
	return false
}

func parseCondition(s string) condResult {
	tokens, err := tokenizeCondition(s)
	if err != nil {
		return condResult{err: err}
	}
	if len(tokens) == 0 {
		return condResult{err: fmt.Errorf("empty condition")}
	}
	var res condResult
	seen := map[string]bool{}
	for i, t := range tokens {
		if t.kind != "ident" {
			continue
		}
		if !seen[t.text] {
			seen[t.text] = true
			res.idents = append(res.idents, t.text)
		}
		if i+2 < len(tokens) && tokens[i+1].kind == "op" && isCompareOp(tokens[i+1].text) {
			lit := tokens[i+2]
			switch lit.kind {
			case "number", "string", "bool":
				if lit.kind == "bool" || lit.kind == "string" || lit.kind == "number" {
					// Only accept numeric literal with optional sign handled as separate op.
					res.comparisons = append(res.comparisons, comparison{ident: t.text, literalKind: lit.kind, literal: lit.text})
				}
			}
		}
	}
	// Negative numeric literal: ident >= -1
	for i := 0; i+3 < len(tokens); i++ {
		if tokens[i].kind == "ident" && tokens[i+1].kind == "op" && isCompareOp(tokens[i+1].text) &&
			tokens[i+2].kind == "op" && tokens[i+2].text == "-" && tokens[i+3].kind == "number" {
			res.comparisons = append(res.comparisons, comparison{ident: tokens[i].text, literalKind: "number", literal: "-" + tokens[i+3].text})
		}
	}
	// Balanced parentheses sanity check.
	depth := 0
	for _, t := range tokens {
		if t.kind == "op" && t.text == "(" {
			depth++
		} else if t.kind == "op" && t.text == ")" {
			depth--
			if depth < 0 {
				return condResult{err: fmt.Errorf("unbalanced parentheses")}
			}
		}
	}
	if depth != 0 {
		return condResult{err: fmt.Errorf("unbalanced parentheses")}
	}
	return res
}
