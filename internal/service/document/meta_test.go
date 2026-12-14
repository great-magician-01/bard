package document

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestParseMetaPatchSplitsMergeAndDelete(t *testing.T) {
	patch, err := parseMetaPatch(json.RawMessage(`{"keep":1,"drop":null,"nested":{"a":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	var updates map[string]any
	if err := json.Unmarshal(patch.updates, &updates); err != nil {
		t.Fatalf("updates are not a JSON object: %v", err)
	}
	if _, ok := updates["drop"]; ok {
		t.Fatal("keys patched with null must be deleted, not merged")
	}
	if updates["keep"] != float64(1) {
		t.Fatalf("keep = %#v", updates["keep"])
	}
	if !reflect.DeepEqual(patch.removed, []string{"drop"}) {
		t.Fatalf("removed = %#v", patch.removed)
	}
	nested, _ := updates["nested"].(map[string]any)
	if nested["a"] != true {
		t.Fatalf("nested value lost: %#v", updates["nested"])
	}
}

func TestParseMetaPatchEmptyAndInvalid(t *testing.T) {
	for _, raw := range []json.RawMessage{nil, json.RawMessage(`null`), json.RawMessage(`{}`)} {
		patch, err := parseMetaPatch(raw)
		if err != nil {
			t.Fatalf("parseMetaPatch(%q): %v", raw, err)
		}
		if string(patch.updates) != "{}" {
			t.Fatalf("updates = %s, want {}", patch.updates)
		}
		if len(patch.removed) != 0 {
			t.Fatalf("removed = %#v, want empty", patch.removed)
		}
	}
	if _, err := parseMetaPatch(json.RawMessage(`[1,2]`)); err == nil {
		t.Fatal("a JSON array must be rejected as meta")
	}
}
