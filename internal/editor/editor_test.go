package editor

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestWordCount(t *testing.T) {
	cases := []struct {
		in    string
		punct bool
		want  int
	}{
		{"你好，世界。", true, 6},
		{"你好，世界。", false, 4},
		{"hello world", true, 2},
		{"abc123", true, 1},
		{"2026 年", true, 2},
		{"——……", true, 4},
		{"", true, 0},
	}
	for _, c := range cases {
		if got := WordCount(c.in, c.punct); got != c.want {
			t.Errorf("WordCount(%q, %v) = %d, want %d", c.in, c.punct, got, c.want)
		}
	}
}

func TestSortKeys(t *testing.T) {
	first, err := Between("", "")
	if err != nil {
		t.Fatal(err)
	}
	before, err := Between("", first)
	if err != nil {
		t.Fatal(err)
	}
	after, err := Between(first, "")
	if err != nil {
		t.Fatal(err)
	}
	if !(before < first && first < after) {
		t.Fatalf("order broken: %q < %q < %q", before, first, after)
	}
	mid, err := Between("a", "b")
	if err != nil {
		t.Fatal(err)
	}
	if !(mid > "a" && mid < "b") {
		t.Fatalf("Between(a,b)=%q", mid)
	}
	keys, err := BetweenMany("", "", 30)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i, k := range keys {
		if seen[k] {
			t.Fatalf("duplicate key %q", k)
		}
		seen[k] = true
		if i > 0 && keys[i-1] >= k {
			t.Fatalf("keys not sorted at %d: %q >= %q", i, keys[i-1], k)
		}
	}
	if _, err := Between("b", "a"); err == nil {
		t.Fatal("expected error for inverted bounds")
	}
}

func TestParseContent(t *testing.T) {
	target := uuid.NewString()
	raw := []byte(`{"type":"doc","content":[
		{"type":"paragraph","content":[{"type":"text","text":"林晚走进酒馆。"}]},
		{"type":"dialogue","attrs":{"speaker":"林晚"},"content":[{"type":"text","text":"你来了。"}]},
		{"type":"choice","content":[{"type":"choice_option","attrs":{"target_document_id":"` + target + `","condition":"好感 >= 3"},"content":[{"type":"text","text":"追问"}]}]}
	]}`)
	parsed, err := ParseContent(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Blocks) != 4 {
		t.Fatalf("blocks = %d, want 4", len(parsed.Blocks))
	}
	ids := map[string]bool{}
	for _, b := range parsed.Blocks {
		if b.BlockID == "" || ids[b.BlockID] {
			t.Fatalf("bad block id %q", b.BlockID)
		}
		ids[b.BlockID] = true
	}
	if parsed.Blocks[1].SpeakerName != "林晚" || parsed.Blocks[1].Text != "你来了。" {
		t.Fatalf("dialogue block = %+v", parsed.Blocks[1])
	}
	opt := parsed.Blocks[3]
	if opt.Type != TypeChoiceOption || opt.TargetDocumentID != target || opt.Condition != "好感 >= 3" || !opt.HasCondition {
		t.Fatalf("option block = %+v", opt)
	}
	if !strings.Contains(parsed.Text, "林晚：你来了。") || !strings.Contains(parsed.Text, "追问") {
		t.Fatalf("text = %q", parsed.Text)
	}
	again, err := ParseContent(parsed.Content)
	if err != nil {
		t.Fatal(err)
	}
	if again.Hash != parsed.Hash {
		t.Fatalf("normalization is not stable: %s vs %s", parsed.Hash, again.Hash)
	}
	if _, err := ParseContent([]byte("not json")); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestParseContentDeduplicatesBlockIDs(t *testing.T) {
	raw := []byte(`{"type":"doc","content":[
		{"type":"paragraph","attrs":{"block_id":"b_duplicated1"},"content":[{"type":"text","text":"一"}]},
		{"type":"paragraph","attrs":{"block_id":"b_duplicated1"},"content":[{"type":"text","text":"二"}]},
		{"type":"choice","attrs":{"block_id":"b_duplicated1"},"content":[
			{"type":"choice_option","attrs":{"block_id":"b_duplicated1","condition":"好感 >= 3"},"content":[{"type":"text","text":"追问"}]}
		]}
	]}`)
	parsed, err := ParseContent(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Blocks) != 4 {
		t.Fatalf("blocks = %d, want 4", len(parsed.Blocks))
	}
	if parsed.Blocks[0].BlockID != "b_duplicated1" {
		t.Fatalf("first block should keep its id, got %q", parsed.Blocks[0].BlockID)
	}
	ids := map[string]bool{}
	for _, b := range parsed.Blocks {
		if b.BlockID == "" || ids[b.BlockID] {
			t.Fatalf("duplicate or empty block id %q survived normalization", b.BlockID)
		}
		ids[b.BlockID] = true
	}
	// Normalization must be stable so re-saving cannot churn revisions.
	again, err := ParseContent(parsed.Content)
	if err != nil {
		t.Fatal(err)
	}
	if again.Hash != parsed.Hash {
		t.Fatalf("dedup is not stable: %s vs %s", again.Hash, parsed.Hash)
	}
}

func TestTemplateAssignsBlocks(t *testing.T) {
	for _, kind := range []string{"volume", "chapter", "outline", "world", "character", "numeric", "plot", "scene", "note"} {
		parsed, err := ParseContent(Template(kind, "标题"))
		if err != nil {
			t.Fatalf("template %s: %v", kind, err)
		}
		if kind == "numeric" {
			found := false
			for _, b := range parsed.Blocks {
				if b.Type == "table" {
					found = true
				}
			}
			if !found {
				t.Fatalf("numeric template missing table")
			}
		}
	}
}

func TestAhoMatcherLongestOverlap(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	m := BuildMatcher([]MatchEntry{{a, "白鹭"}, {b, "白鹭酒馆"}, {a, "晚晚"}})
	matches := m.FindAll("去白鹭酒馆找晚晚")
	if len(matches) != 2 {
		t.Fatalf("matches = %+v", matches)
	}
	if matches[0].Text != "白鹭酒馆" || matches[0].EntityID != b {
		t.Fatalf("longest overlap not chosen: %+v", matches[0])
	}
	if matches[1].Text != "晚晚" {
		t.Fatalf("second match = %+v", matches[1])
	}
	// Single-rune patterns are ignored.
	if m2 := BuildMatcher([]MatchEntry{{a, "林"}}); len(m2.FindAll("林晚")) != 0 {
		t.Fatal("single rune pattern should be ignored")
	}
}
