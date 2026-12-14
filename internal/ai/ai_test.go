package ai

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/great-magician-01/bard/internal/entity"
)

type fakeProvider struct {
	modes []string
	fn    func(req ChatRequest) (*ChatResult, error)
}

func (f *fakeProvider) Chat(ctx context.Context, req ChatRequest) (*ChatResult, error) {
	f.modes = append(f.modes, req.JSONMode)
	return f.fn(req)
}

func (f *fakeProvider) ChatStream(ctx context.Context, req ChatRequest, onDelta func(string) error) (*ChatResult, error) {
	_ = onDelta("chunk")
	return &ChatResult{Content: "chunk"}, nil
}

func TestExtractJSONObject(t *testing.T) {
	cases := []struct {
		in   string
		want string
		fail bool
	}{
		{`{"a":1}`, `{"a":1}`, false},
		{"```json\n{\"a\": {\"b\": \"x}\"}}\n```", `{"a": {"b": "x}"}}`, false},
		{"前缀说明 {\"ok\":true} 后缀", `{"ok":true}`, false},
		{"没有对象", "", true},
		{"{\"unterminated\": ", "", true},
	}
	for _, c := range cases {
		got, err := ExtractJSONObject(c.in)
		if c.fail {
			if err == nil {
				t.Errorf("expected error for %q", c.in)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("ExtractJSONObject(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}

func TestCompleteJSONFallsBackFromSchema(t *testing.T) {
	fp := &fakeProvider{fn: func(req ChatRequest) (*ChatResult, error) {
		switch req.JSONMode {
		case "json_schema":
			return nil, &ProviderError{Status: 400, Message: "response_format json_schema unsupported"}
		case "json_object":
			return &ChatResult{Content: "```json\n{\"ok\":true}\n```"}, nil
		default:
			return &ChatResult{Content: "{\"ok\":true}"}, nil
		}
	}}
	caps := entity.Capabilities{JSONSchema: true}
	res, raw, err := CompleteJSON(context.Background(), fp, ChatRequest{Model: "m"}, caps, "extract")
	if err != nil || res == nil || raw != `{"ok":true}` {
		t.Fatalf("res=%+v raw=%q err=%v", res, raw, err)
	}
	if strings.Join(fp.modes, ",") != "json_schema,json_object" {
		t.Fatalf("modes=%v", fp.modes)
	}
}

func TestCompleteJSONFallsBackToPlain(t *testing.T) {
	fp := &fakeProvider{fn: func(req ChatRequest) (*ChatResult, error) {
		switch req.JSONMode {
		case "json_object":
			return &ChatResult{Content: "not json at all"}, nil
		default:
			return &ChatResult{Content: "answer: {\"value\": 3}"}, nil
		}
	}}
	_, raw, err := CompleteJSON(context.Background(), fp, ChatRequest{Model: "m"}, entity.Capabilities{}, "summary")
	if err != nil || raw != `{"value": 3}` {
		t.Fatalf("raw=%q err=%v", raw, err)
	}
	if strings.Join(fp.modes, ",") != "json_object,plain" {
		t.Fatalf("modes=%v", fp.modes)
	}
	if !strings.Contains(fp.modes[0], "json_object") || len(fp.modes) != 2 {
		t.Fatalf("unexpected modes %v", fp.modes)
	}
}

func TestCompleteJSONPropagatesRetryable(t *testing.T) {
	fp := &fakeProvider{fn: func(req ChatRequest) (*ChatResult, error) {
		return nil, &ProviderError{Status: 429, Message: "rate limited"}
	}}
	_, _, err := CompleteJSON(context.Background(), fp, ChatRequest{Model: "m"}, entity.Capabilities{}, "summary")
	if err == nil || !IsRetryable(err) {
		t.Fatalf("expected retryable error, got %v", err)
	}
	if len(fp.modes) != 1 {
		t.Fatalf("should not degrade on 429: %v", fp.modes)
	}
}

func TestAssembleContextBudget(t *testing.T) {
	target := strings.Repeat("字", 2000)
	small := ContextInput{MaxContext: 1500, MaxOutput: 200, Target: target}
	if _, err := AssembleContext(small); !errors.Is(err, ErrContextTooLong) {
		t.Fatalf("expected ErrContextTooLong, got %v", err)
	}
	big := ContextInput{
		MaxContext: 1500, MaxOutput: 200,
		Global: "项目背景", Entities: strings.Repeat("设定\n", 300),
		Foreshadowing: "伏笔", Recent: "近期", Target: "短正文",
	}
	out, err := AssembleContext(big)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "短正文") || !strings.Contains(out, "项目背景") {
		t.Fatalf("context missing key layers: %q", out[:minInt(len(out), 120)])
	}
	if EstimateTokens(out) > 1500 {
		t.Fatalf("context over budget: %d tokens", EstimateTokens(out))
	}
}

func TestEstimateTokens(t *testing.T) {
	if got := EstimateTokens("中文ab"); got != 3 {
		t.Fatalf("EstimateTokens = %d, want 3", got)
	}
}

func TestEncryptDecrypt(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	enc, err := EncryptSecret(key, "sk-test-secret")
	if err != nil || len(enc) == 0 {
		t.Fatalf("encrypt: %v", err)
	}
	plain, err := DecryptSecret(key, enc)
	if err != nil || plain != "sk-test-secret" {
		t.Fatalf("decrypt: %q %v", plain, err)
	}
	if _, err := DecryptSecret([]byte("ffffffffffffffffffffffffffffffff"), enc); err == nil {
		t.Fatal("wrong key must fail")
	}
	enc2, _ := EncryptSecret(key, "sk-test-secret")
	if string(enc) == string(enc2) {
		t.Fatal("encryption must use a random nonce")
	}
}

func TestPromptsAndSchemasLoad(t *testing.T) {
	names := PromptNames()
	if len(names) < 9 {
		t.Fatalf("prompt names = %v", names)
	}
	for _, n := range names {
		if PromptVersion(n) == "" {
			t.Errorf("empty prompt version for %s", n)
		}
	}
	for _, s := range []string{"extract", "normalize", "summary", "rollup_summary", "findings", "art_prompts"} {
		if SchemaFor(s) == nil {
			t.Errorf("missing schema %s", s)
		}
	}
}
