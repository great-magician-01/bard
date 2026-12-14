package ai

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/great-magician-01/bard/internal/entity"
)

func TestRunExtractEvalScoresHitsAndMisses(t *testing.T) {
	fp := &fakeProvider{fn: func(req ChatRequest) (*ChatResult, error) {
		content := `{"entities":[` +
			`{"temp_id":"t1","kind":"character","name":"林晚","aliases":["晚晚"],"summary":"记者","attributes":{},"confidence":0.9},` +
			`{"temp_id":"t2","kind":"location","name":"白鹭酒馆","aliases":[],"summary":"酒馆","attributes":{},"confidence":0.9}],` +
			`"mentions":[],"facts":[{"temp_id":"t1","type":"state","content":"林晚持有顾怀舟给的铜钥匙","block_id":"","quote":"","confidence":0.8}],` +
			`"relations":[],"foreshadowing":{"setups":[],"payoffs":[]}}`
		return &ChatResult{
			ToolCalls: []ToolCall{{
				ID: "call_1", Type: "function",
				Function: ToolCallFunction{Name: "extract", Arguments: content},
			}},
			Usage: Usage{TokensIn: 120, TokensOut: 60},
		}, nil
	}}
	profile := &entity.ModelProfile{
		Name: "测试档", Model: "mock", BaseURL: "http://example.invalid",
		Capabilities: entity.Capabilities{MaxContext: 32000, MaxOutput: 4096},
	}
	var buf bytes.Buffer
	if err := RunExtractEval(context.Background(), fp, profile, "k", "testdata/extract", 5*time.Second, &buf); err != nil {
		t.Fatalf("RunExtractEval: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"实体命中 2/2（100.0%）", "事实命中 1/1（100.0%）", "合计", "漏报实体 0", "漏报事实 0", "tokens 120/60"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestScoreExtractEvalReportsMissesAndExtras(t *testing.T) {
	c := evalCase{Name: "miss"}
	c.Expected.Entities = []EvalExpectedEntity{
		{Kind: "character", Name: "林晚", Aliases: []string{"晚晚"}},
		{Kind: "location", Name: "白鹭酒馆"},
	}
	c.Expected.Facts = []EvalExpectedFact{{Content: "持有铜钥匙"}}
	got := extractOutput{
		Entities: []exEntity{
			{TempID: "t1", Kind: "character", Name: "晚晚"},
			{TempID: "t2", Kind: "faction", Name: "雾港晨报"},
		},
		Facts: []exFact{{TempID: "t1", Content: "林晚没有拿到任何东西"}},
	}
	res := scoreExtractEval(c, got)
	if res.EntitiesHit != 1 || res.EntitiesExpected != 2 {
		t.Errorf("entity hits = %d/%d, want 1/2", res.EntitiesHit, res.EntitiesExpected)
	}
	if len(res.EntityMisses) != 1 || !strings.Contains(res.EntityMisses[0], "白鹭酒馆") {
		t.Errorf("entity misses = %v", res.EntityMisses)
	}
	if len(res.EntityExtras) != 1 || !strings.Contains(res.EntityExtras[0], "雾港晨报") {
		t.Errorf("entity extras = %v", res.EntityExtras)
	}
	if res.FactsHit != 0 || len(res.FactMisses) != 1 {
		t.Errorf("facts = %d misses=%v, want 0 and 1 miss", res.FactsHit, res.FactMisses)
	}
}
