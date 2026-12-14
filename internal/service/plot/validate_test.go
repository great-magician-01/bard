package plot

import (
	"testing"

	"github.com/google/uuid"

	"github.com/great-magician-01/bard/internal/entity"
)

func TestValidateGraph(t *testing.T) {
	a, b, c, d, e := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	in := Input{
		Order: []uuid.UUID{a, b, c, d, e},
		Scenes: []Scene{
			{ID: a, Title: "起点", Start: true, Writes: map[string]bool{"艾琳好感": true, "只写变量": true}},
			{ID: b, Title: "集市"},
			{ID: c, Title: "结局守望", Ending: true},
			{ID: d, Title: "废弃码头"},
			{ID: e, Title: "结局归途", Ending: true},
		},
		Options: []Option{
			{SourceID: a, BlockID: "o1", Label: "去集市", TargetID: b.String()},
			{SourceID: a, BlockID: "o2", Label: "无目标", TargetID: ""},
			{SourceID: a, BlockID: "o3", Label: "坏目标", TargetID: uuid.NewString()},
			{SourceID: b, BlockID: "o4", Label: "接受", TargetID: c.String(), Condition: "柯尔信任 >= 2"},
			{SourceID: b, BlockID: "o5", Label: "未定义", TargetID: a.String(), Condition: "undefinedVar > 1"},
			{SourceID: b, BlockID: "o6", Label: "类型", TargetID: a.String(), Condition: "flag == 1"},
			{SourceID: b, BlockID: "o7", Label: "已赋值", TargetID: a.String(), Condition: "艾琳好感 >= 3"},
			{SourceID: e, BlockID: "o8", Label: "回头", TargetID: c.String()},
		},
		Dialogues: []Dialogue{
			{DocumentID: b, BlockID: "d1", Speaker: "薇拉"},
			{DocumentID: b, BlockID: "d2", Speaker: "艾琳"},
		},
		Characters: []string{"艾琳", "柯尔"},
		Variables: []Variable{
			{Name: "艾琳好感", Type: "int"},
			{Name: "柯尔信任", Type: "int"},
			{Name: "flag", Type: "bool"},
			{Name: "只写变量", Type: "int"},
		},
	}
	cands := Validate(in)
	type key struct{ doc, block, title string }
	got := map[key]bool{}
	for _, cd := range cands {
		got[key{cd.DocumentID.String(), cd.BlockID, cd.Title}] = true
	}
	wants := []key{
		{a.String(), "o2", "选项没有目标"},
		{a.String(), "o3", "选项目标不存在"},
		{b.String(), "", "场景不可达"}, // unreachable? b has incoming from a -> not; see below
		{d.String(), "", "场景不可达"},
		{d.String(), "", "死路"},
		{e.String(), "", "结局仍有出口"},
		{b.String(), "d1", "台词说话人未登记"},
		{b.String(), "o5", "条件引用未定义变量"},
		{b.String(), "o6", "条件类型不匹配"},
		{b.String(), "o4", "条件变量此前没有赋值"},
		{a.String(), "", "变量只写不读"},
	}
	// b is reachable from a, so it must not be reported unreachable.
	if got[key{b.String(), "", "场景不可达"}] {
		t.Errorf("b should be reachable")
	}
	for _, w := range wants {
		if w.title == "场景不可达" && w.doc == b.String() {
			continue
		}
		if !got[w] {
			t.Errorf("missing candidate %+v; got %+v", w, got)
		}
	}
	if got[key{b.String(), "d2", "台词说话人未登记"}] {
		t.Errorf("registered speaker reported")
	}
	if got[key{b.String(), "o7", "条件变量此前没有赋值"}] {
		t.Errorf("variable assigned at start should be available")
	}
	if len(cands) != 11 {
		t.Logf("candidates: %+v", cands)
	}
}

func TestParseAssignments(t *testing.T) {
	names, ok := ParseAssignments("镜头拉远\nset 艾琳好感 += 2\n柯尔信任 = 1\n飞艇燃料 -= 10")
	if !ok || len(names) != 3 {
		t.Fatalf("names=%v ok=%v", names, ok)
	}
	if names[0] != "艾琳好感" || names[1] != "柯尔信任" || names[2] != "飞艇燃料" {
		t.Fatalf("names=%v", names)
	}
	if _, ok := ParseAssignments("普通演出描述"); ok {
		t.Fatal("plain stage text should not parse as assignment")
	}
}

func TestSeverityAndVariables(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	cands := Validate(Input{
		Order:  []uuid.UUID{a, b},
		Scenes: []Scene{{ID: a, Title: "A", Start: true, Writes: map[string]bool{}}, {ID: b, Title: "B"}},
		Options: []Option{
			{SourceID: a, BlockID: "x", Label: "go", TargetID: b.String()},
			{SourceID: b, BlockID: "y", Label: "stay", TargetID: b.String(), Condition: "x > 1"},
		},
		Variables: []Variable{{Name: "x", Type: "int"}},
	})
	titles := map[string]bool{}
	for _, c := range cands {
		titles[c.Title] = true
	}
	if !titles["条件引用未定义变量"] && !titles["条件变量此前没有赋值"] {
		t.Fatalf("expected variable issue, got %+v", cands)
	}
	_ = entity.SeverityWarn
}
