package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/great-magician-01/bard/internal/entity"
)

// EvalExpectedEntity is one expected entity in an extraction eval case.
type EvalExpectedEntity struct {
	Kind    string   `json:"kind"`
	Name    string   `json:"name"`
	Aliases []string `json:"aliases"`
}

// EvalExpectedFact is one expected fact in an extraction eval case.
type EvalExpectedFact struct {
	Entity  string `json:"entity"`
	Type    string `json:"type"`
	Content string `json:"content"`
}

type evalCase struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Text     string `json:"text"`
	Expected struct {
		Entities []EvalExpectedEntity `json:"entities"`
		Facts    []EvalExpectedFact   `json:"facts"`
	} `json:"expected"`
}

// EvalCaseResult reports the extraction score of one case.
type EvalCaseResult struct {
	Name             string
	EntitiesExpected int
	EntitiesHit      int
	EntityMisses     []string
	EntityExtras     []string
	FactsExpected    int
	FactsHit         int
	FactMisses       []string
	TokensIn         int
	TokensOut        int
	Err              error
}

// ResolveEvalProfile picks the profile for an eval run: the named enabled
// profile when name is non-empty, otherwise the same profile the extract
// purpose would use.
func (s *Service) ResolveEvalProfile(ctx context.Context, name string) (*entity.ModelProfile, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return s.resolveProfile(ctx, entity.PurposeExtract)
	}
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT id FROM model_profiles WHERE name = $1 AND enabled = true`, name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", entity.BadRequest("ai_not_configured", fmt.Sprintf("模型档案 %q 不存在或已停用", name))
	}
	if err != nil {
		return nil, "", err
	}
	profile, err := s.loadProfile(ctx, id)
	if err != nil {
		return nil, "", err
	}
	key, err := DecryptSecret(s.secret, profile.APIKeyEnc)
	if err != nil {
		return nil, "", err
	}
	return profile, key, nil
}

// RunExtractEval runs every .json case in dir through the extraction prompt
// with the given model profile and prints hits, misses and extras per case.
func RunExtractEval(ctx context.Context, provider Provider, profile *entity.ModelProfile, apiKey, dir string, timeout time.Duration, out io.Writer) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("评测样例目录 %s 不存在或不可读：%w（放入 .json 样例后重试，格式见 testdata/extract/README.md）", dir, err)
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		files = append(files, e.Name())
	}
	sort.Strings(files)
	if len(files) == 0 {
		return fmt.Errorf("目录 %s 中没有 .json 评测样例（格式见 testdata/extract/README.md）", dir)
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	caps := profile.Capabilities.Normalize()
	fmt.Fprintf(out, "eval extract：模型档案 %s（模型 %s），样例 %d 条，目录 %s\n", profile.Name, profile.Model, len(files), dir)

	results := make([]EvalCaseResult, 0, len(files))
	var firstErr error
	for _, file := range files {
		res := EvalCaseResult{Name: strings.TrimSuffix(file, filepath.Ext(file))}
		raw, rerr := os.ReadFile(filepath.Join(dir, file))
		if rerr != nil {
			res.Err = rerr
		} else {
			var c evalCase
			if uerr := json.Unmarshal(raw, &c); uerr != nil {
				res.Err = fmt.Errorf("解析样例失败：%w", uerr)
			} else {
				if strings.TrimSpace(c.Name) != "" {
					res.Name = c.Name
				}
				if strings.TrimSpace(c.Text) == "" {
					res.Err = errors.New("样例缺少 text 正文")
				} else {
					res = runExtractEvalCase(ctx, provider, profile, apiKey, caps, c, timeout)
					res.Name = c.Name
					if strings.TrimSpace(res.Name) == "" {
						res.Name = strings.TrimSuffix(file, filepath.Ext(file))
					}
				}
			}
		}
		results = append(results, res)
		printEvalCase(out, res)
		if res.Err != nil && firstErr == nil {
			firstErr = res.Err
		}
	}
	printEvalSummary(out, results)
	if firstErr != nil {
		return fmt.Errorf("eval extract 有失败样例：%w", firstErr)
	}
	return nil
}

func runExtractEvalCase(ctx context.Context, provider Provider, profile *entity.ModelProfile, apiKey string, caps entity.Capabilities, c evalCase, timeout time.Duration) EvalCaseResult {
	kind := strings.ToLower(strings.TrimSpace(c.Kind))
	if kind == "" {
		kind = "novel"
	}
	spec, ok := entity.SpecFor(kind)
	if !ok {
		return EvalCaseResult{Name: c.Name, Err: fmt.Errorf("不支持的项目类型 %q", kind)}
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
	prompt, err := RenderPrompt("extract", map[string]any{
		"ProjectKind":        kind,
		"AllowedEntityKinds": strings.Join(allowedKinds, ", "),
		"AttributeHints":     strings.Join(attrHints, "；"),
		"KnownEntities":      "（暂无）",
		"DictionaryHints":    "（无）",
		"OpenForeshadowing":  "（暂无）",
	})
	if err != nil {
		return EvalCaseResult{Name: c.Name, Err: err}
	}
	ctxText, aerr := AssembleContext(ContextInput{
		ReserveTokens: EstimateTokens(prompt),
		MaxContext:    caps.MaxContext,
		MaxOutput:     caps.MaxOutput,
		Global:        "项目：抽取评测；文档：" + c.Name + "（chapter）",
		TargetLabel:   "待抽取正文（带块 ID）",
		Target:        c.Text,
	})
	if aerr != nil {
		return EvalCaseResult{Name: c.Name, Err: aerr}
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	chatRes, rawObj, err := CompleteJSON(callCtx, provider, ChatRequest{
		BaseURL: profile.BaseURL, APIKey: apiKey, Model: profile.Model,
		Messages:    []Message{{Role: "system", Content: prompt}, {Role: "user", Content: ctxText}},
		Temperature: 0.1, MaxTokens: minInt(caps.MaxOutput, 4096),
	}, caps, "extract")
	if err != nil {
		res := EvalCaseResult{Name: c.Name, Err: err}
		if chatRes != nil {
			res.TokensIn = chatRes.Usage.TokensIn
			res.TokensOut = chatRes.Usage.TokensOut
		}
		return res
	}
	var extracted extractOutput
	if err := json.Unmarshal([]byte(rawObj), &extracted); err != nil {
		return EvalCaseResult{Name: c.Name, TokensIn: chatRes.Usage.TokensIn, TokensOut: chatRes.Usage.TokensOut, Err: fmt.Errorf("解析模型输出失败：%w", err)}
	}
	res := scoreExtractEval(c, extracted)
	res.TokensIn = chatRes.Usage.TokensIn
	res.TokensOut = chatRes.Usage.TokensOut
	return res
}

func scoreExtractEval(c evalCase, extracted extractOutput) EvalCaseResult {
	res := EvalCaseResult{
		Name:             c.Name,
		EntitiesExpected: len(c.Expected.Entities),
		FactsExpected:    len(c.Expected.Facts),
	}
	used := make([]bool, len(extracted.Entities))
	for _, exp := range c.Expected.Entities {
		hit := false
		for i, got := range extracted.Entities {
			if exp.Kind != "" && got.Kind != "" && !strings.EqualFold(exp.Kind, got.Kind) {
				continue
			}
			if entityNameMatches(exp, got) {
				hit = true
				used[i] = true
				break
			}
		}
		if hit {
			res.EntitiesHit++
		} else {
			res.EntityMisses = append(res.EntityMisses, exp.Kind+" "+exp.Name)
		}
	}
	for i, got := range extracted.Entities {
		if !used[i] {
			res.EntityExtras = append(res.EntityExtras, strings.TrimSpace(got.Kind+" "+got.Name))
		}
	}
	for _, exp := range c.Expected.Facts {
		want := normalizeEntityName(exp.Content)
		hit := false
		if want != "" {
			for _, got := range extracted.Facts {
				have := normalizeEntityName(got.Content)
				if have != "" && (strings.Contains(have, want) || strings.Contains(want, have)) {
					hit = true
					break
				}
			}
		}
		if hit {
			res.FactsHit++
		} else {
			res.FactMisses = append(res.FactMisses, exp.Content)
		}
	}
	return res
}

func entityNameMatches(exp EvalExpectedEntity, got exEntity) bool {
	want := map[string]bool{}
	for _, n := range append([]string{exp.Name}, exp.Aliases...) {
		if k := normalizeEntityName(n); k != "" {
			want[k] = true
		}
	}
	for _, n := range append([]string{got.Name}, got.Aliases...) {
		if k := normalizeEntityName(n); k != "" && want[k] {
			return true
		}
	}
	return false
}

func evalPct(hit, total int) string {
	if total == 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", float64(hit)*100/float64(total))
}

func printEvalCase(out io.Writer, r EvalCaseResult) {
	if r.Err != nil {
		fmt.Fprintf(out, "[%s] 失败：%v\n", r.Name, r.Err)
		return
	}
	fmt.Fprintf(out, "[%s] 实体 %d/%d（%s）· 事实 %d/%d（%s）· tokens %d/%d\n",
		r.Name, r.EntitiesHit, r.EntitiesExpected, evalPct(r.EntitiesHit, r.EntitiesExpected),
		r.FactsHit, r.FactsExpected, evalPct(r.FactsHit, r.FactsExpected), r.TokensIn, r.TokensOut)
	if len(r.EntityMisses) > 0 {
		fmt.Fprintf(out, "  漏报实体：%s\n", strings.Join(r.EntityMisses, "、"))
	}
	if len(r.EntityExtras) > 0 {
		fmt.Fprintf(out, "  多余实体：%s\n", strings.Join(r.EntityExtras, "、"))
	}
	if len(r.FactMisses) > 0 {
		fmt.Fprintf(out, "  漏报事实：%s\n", strings.Join(r.FactMisses, "、"))
	}
}

func printEvalSummary(out io.Writer, results []EvalCaseResult) {
	var okCases, entExp, entHit, factExp, factHit, missEnt, missFact, tin, tout int
	for _, r := range results {
		if r.Err != nil {
			continue
		}
		okCases++
		entExp += r.EntitiesExpected
		entHit += r.EntitiesHit
		factExp += r.FactsExpected
		factHit += r.FactsHit
		missEnt += len(r.EntityMisses)
		missFact += len(r.FactMisses)
		tin += r.TokensIn
		tout += r.TokensOut
	}
	fmt.Fprintf(out, "合计：样例 %d（成功 %d）· 实体命中 %d/%d（%s）· 事实命中 %d/%d（%s）· 漏报实体 %d · 漏报事实 %d · tokens %d/%d\n",
		len(results), okCases, entHit, entExp, evalPct(entHit, entExp), factHit, factExp, evalPct(factHit, factExp),
		missEnt, missFact, tin, tout)
}
