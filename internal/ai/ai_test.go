package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeProvider struct {
	reqs []ChatRequest
	fn   func(req ChatRequest) (*ChatResult, error)
}

func (f *fakeProvider) Chat(ctx context.Context, req ChatRequest) (*ChatResult, error) {
	cp := req
	cp.Messages = append([]Message(nil), req.Messages...)
	f.reqs = append(f.reqs, cp)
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

func TestCompleteJSONCallsTool(t *testing.T) {
	fp := &fakeProvider{fn: func(req ChatRequest) (*ChatResult, error) {
		if len(req.Tools) != 1 || req.Tools[0].Function.Name != "extract" {
			t.Fatalf("tools = %+v", req.Tools)
		}
		return &ChatResult{
			ToolCalls: []ToolCall{{
				ID: "call_1", Type: "function",
				Function: ToolCallFunction{Name: "extract", Arguments: `{"entities":[]}`},
			}},
			Usage: Usage{TokensIn: 3, TokensOut: 2},
		}, nil
	}}
	res, raw, err := CompleteJSON(context.Background(), fp, ChatRequest{Model: "m"}, "extract")
	if err != nil || res == nil || raw != `{"entities":[]}` {
		t.Fatalf("res=%+v raw=%q err=%v", res, raw, err)
	}
	if res.Usage.TokensIn != 3 || res.Usage.TokensOut != 2 {
		t.Fatalf("usage=%d/%d", res.Usage.TokensIn, res.Usage.TokensOut)
	}
	if len(fp.reqs) != 1 {
		t.Fatalf("calls = %d, want 1", len(fp.reqs))
	}
}

func TestCompleteJSONFollowsUpWhenToolNotCalled(t *testing.T) {
	var fp *fakeProvider
	fp = &fakeProvider{fn: func(req ChatRequest) (*ChatResult, error) {
		if len(fp.reqs) == 1 {
			return &ChatResult{Content: `{"ok":true}`, Usage: Usage{TokensIn: 10, TokensOut: 5}}, nil
		}
		return &ChatResult{
			ToolCalls: []ToolCall{{
				ID: "call_2", Type: "function",
				Function: ToolCallFunction{Name: "summary", Arguments: "```json\n{\"summary\":\"摘要\"}\n```"},
			}},
			Usage: Usage{TokensIn: 20, TokensOut: 7},
		}, nil
	}}
	res, raw, err := CompleteJSON(context.Background(), fp, ChatRequest{
		Model:    "m",
		Messages: []Message{{Role: "system", Content: "sys"}, {Role: "user", Content: "text"}},
	}, "summary")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if raw != `{"summary":"摘要"}` {
		t.Fatalf("raw = %q", raw)
	}
	if res.Usage.TokensIn != 30 || res.Usage.TokensOut != 12 {
		t.Fatalf("usage = %d/%d, want 30/12", res.Usage.TokensIn, res.Usage.TokensOut)
	}
	if len(fp.reqs) != 2 {
		t.Fatalf("calls = %d, want 2", len(fp.reqs))
	}
	second := fp.reqs[1].Messages
	if len(second) != 4 {
		t.Fatalf("follow-up messages = %+v", second)
	}
	if second[2].Role != "assistant" || second[2].Content != `{"ok":true}` || second[3].Role != "user" || !strings.Contains(second[3].Content, "summary") {
		t.Fatalf("follow-up conversation = %+v", second)
	}
	if len(fp.reqs[1].Tools) != 1 || fp.reqs[1].Tools[0].Function.Name != "summary" {
		t.Fatalf("follow-up tools = %+v", fp.reqs[1].Tools)
	}
}

func TestCompleteJSONRetriesMalformedToolArguments(t *testing.T) {
	var fp *fakeProvider
	fp = &fakeProvider{fn: func(req ChatRequest) (*ChatResult, error) {
		if len(fp.reqs) == 1 {
			return &ChatResult{
				ToolCalls: []ToolCall{{
					ID: "call_1", Type: "function",
					Function: ToolCallFunction{Name: "summary", Arguments: "not json"},
				}},
				Usage: Usage{TokensIn: 4, TokensOut: 1},
			}, nil
		}
		return &ChatResult{
			ToolCalls: []ToolCall{{
				ID: "call_2", Type: "function",
				Function: ToolCallFunction{Name: "summary", Arguments: `{"summary":"ok"}`},
			}},
			Usage: Usage{TokensIn: 5, TokensOut: 2},
		}, nil
	}}
	res, raw, err := CompleteJSON(context.Background(), fp, ChatRequest{Model: "m"}, "summary")
	if err != nil || raw != `{"summary":"ok"}` {
		t.Fatalf("raw=%q err=%v", raw, err)
	}
	if res.Usage.TokensIn != 9 || res.Usage.TokensOut != 3 {
		t.Fatalf("usage = %d/%d, want 9/3", res.Usage.TokensIn, res.Usage.TokensOut)
	}
	if len(fp.reqs) != 2 {
		t.Fatalf("calls = %d, want 2", len(fp.reqs))
	}
	second := fp.reqs[1].Messages
	if len(second) != 3 || second[0].Role != "assistant" || len(second[0].ToolCalls) != 1 || second[1].Role != "tool" || second[1].ToolCallID != "call_1" || second[2].Role != "user" {
		t.Fatalf("follow-up messages = %+v", second)
	}
}

func TestCompleteJSONRejectsNonObjectToolArguments(t *testing.T) {
	cases := []struct {
		name      string
		arguments string
	}{
		{name: "array", arguments: `[{"summary":"bad"}]`},
		{name: "fenced array", arguments: "```json\n[{\"summary\":\"bad\"}]\n```"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var fp *fakeProvider
			fp = &fakeProvider{fn: func(req ChatRequest) (*ChatResult, error) {
				arguments := tc.arguments
				if len(fp.reqs) > 1 {
					arguments = `{"summary":"ok"}`
				}
				return &ChatResult{ToolCalls: []ToolCall{{
					Function: ToolCallFunction{Name: "summary", Arguments: arguments},
				}}}, nil
			}}
			_, raw, err := CompleteJSON(context.Background(), fp, ChatRequest{Model: "m"}, "summary")
			if err != nil || raw != `{"summary":"ok"}` {
				t.Fatalf("raw=%q err=%v", raw, err)
			}
			if len(fp.reqs) != 2 {
				t.Fatalf("calls = %d, want retry after non-object arguments", len(fp.reqs))
			}
		})
	}
}

func TestCompleteJSONNormalizesFollowUpToolCalls(t *testing.T) {
	var fp *fakeProvider
	fp = &fakeProvider{fn: func(req ChatRequest) (*ChatResult, error) {
		if len(fp.reqs) == 1 {
			return &ChatResult{ToolCalls: []ToolCall{
				{Function: ToolCallFunction{Name: "other", Arguments: `{}`}},
				{Function: ToolCallFunction{Name: "summary", Arguments: "not json"}},
			}}, nil
		}
		return &ChatResult{ToolCalls: []ToolCall{{
			Function: ToolCallFunction{Name: "summary", Arguments: `{"summary":"ok"}`},
		}}}, nil
	}}
	_, raw, err := CompleteJSON(context.Background(), fp, ChatRequest{Model: "m"}, "summary")
	if err != nil || raw != `{"summary":"ok"}` {
		t.Fatalf("raw=%q err=%v", raw, err)
	}
	messages := fp.reqs[1].Messages
	if len(messages) != 4 {
		t.Fatalf("follow-up messages = %+v", messages)
	}
	calls := messages[0].ToolCalls
	if messages[0].Role != "assistant" || len(calls) != 2 {
		t.Fatalf("assistant message = %+v", messages[0])
	}
	for i, call := range calls {
		wantID := fmt.Sprintf("call_1_%d", i+1)
		if call.ID != wantID || call.Type != "function" {
			t.Fatalf("normalized call = %+v, want ID %s and function type", call, wantID)
		}
		if messages[i+1].Role != "tool" || messages[i+1].ToolCallID != wantID {
			t.Fatalf("tool result = %+v, want call ID %s", messages[i+1], wantID)
		}
	}
	if !strings.Contains(messages[1].Content, "不可用") || !strings.Contains(messages[2].Content, "参数") || messages[3].Role != "user" {
		t.Fatalf("follow-up feedback = %+v", messages[1:])
	}
}

func TestCompleteJSONPropagatesRetryable(t *testing.T) {
	fp := &fakeProvider{fn: func(req ChatRequest) (*ChatResult, error) {
		return nil, &ProviderError{Status: 429, Message: "rate limited"}
	}}
	_, _, err := CompleteJSON(context.Background(), fp, ChatRequest{Model: "m"}, "summary")
	if err == nil || !IsRetryable(err) {
		t.Fatalf("expected retryable error, got %v", err)
	}
	if len(fp.reqs) != 1 {
		t.Fatalf("should not follow up on 429: %d calls", len(fp.reqs))
	}
}

func TestCompleteJSONStopsAfterFollowUpLimit(t *testing.T) {
	fp := &fakeProvider{fn: func(req ChatRequest) (*ChatResult, error) {
		return &ChatResult{Content: "plain text", Usage: Usage{TokensIn: 1, TokensOut: 1}}, nil
	}}
	res, _, err := CompleteJSON(context.Background(), fp, ChatRequest{Model: "m"}, "summary")
	if err == nil || !strings.Contains(err.Error(), "did not call tool") {
		t.Fatalf("err = %v", err)
	}
	if len(fp.reqs) != maxToolFollowUps+1 {
		t.Fatalf("calls = %d, want %d", len(fp.reqs), maxToolFollowUps+1)
	}
	if res == nil || res.Usage.TokensIn != maxToolFollowUps+1 {
		t.Fatalf("res = %+v", res)
	}
}

func TestBuildOpenAIRequestUsesToolsNotResponseFormat(t *testing.T) {
	tool := ToolFor("summary")
	if tool == nil {
		t.Fatal("missing summary tool")
	}
	body := buildOpenAIRequest(ChatRequest{
		Model: "m", Tools: []Tool{*tool}, ToolChoice: "auto",
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, `"tools"`) || !strings.Contains(text, `"tool_choice":"auto"`) {
		t.Fatalf("request missing tools: %s", text)
	}
	if strings.Contains(text, "response_format") {
		t.Fatalf("request must not force response_format: %s", text)
	}
}

func TestOpenAIChatParsesToolCalls(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"summary","arguments":"{\"summary\":\"摘要\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":4,"completion_tokens":2}}`)
	}))
	defer srv.Close()
	client := NewOpenAIClient()
	res, err := client.Chat(context.Background(), ChatRequest{
		BaseURL: srv.URL, APIKey: "k", Model: "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
		Tools:    []Tool{*ToolFor("summary")},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].Function.Name != "summary" || res.ToolCalls[0].Function.Arguments != `{"summary":"摘要"}` {
		t.Fatalf("tool calls = %+v", res.ToolCalls)
	}
	if res.Usage.TokensIn != 4 || res.Usage.TokensOut != 2 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	tools, _ := got["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("request tools = %v", got["tools"])
	}
	if _, ok := got["response_format"]; ok {
		t.Fatalf("request must not include response_format: %v", got)
	}
}

func TestOpenAIChatParsesInlineToolArguments(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"summary","arguments":{"summary":"摘要"}}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":4,"completion_tokens":2}}`)
	}))
	defer srv.Close()

	res, err := NewOpenAIClient().Chat(context.Background(), ChatRequest{
		BaseURL: srv.URL, Model: "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
		Tools:    []Tool{*ToolFor("summary")},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].Function.Arguments != `{"summary":"摘要"}` {
		t.Fatalf("tool calls = %+v", res.ToolCalls)
	}
}

func TestOpenAIChatEstimatesToolCallOutput(t *testing.T) {
	arguments := `{"summary":"摘要"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"summary","arguments":"{\"summary\":\"摘要\"}"}}]},"finish_reason":"tool_calls"}]}`)
	}))
	defer srv.Close()

	res, err := NewOpenAIClient().Chat(context.Background(), ChatRequest{
		BaseURL: srv.URL, Model: "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
		Tools:    []Tool{*ToolFor("summary")},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	wantOut := EstimateTokens("summary") + EstimateTokens(arguments)
	if !res.Usage.Estimated || res.Usage.TokensOut != wantOut || res.Usage.TokensOut == 0 {
		t.Fatalf("usage = %+v, want estimated output %d", res.Usage, wantOut)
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

func TestEstimateMessagesIncludesToolCalls(t *testing.T) {
	arguments := `{"summary":"摘要"}`
	msgs := []Message{{
		Role: "assistant",
		ToolCalls: []ToolCall{{Function: ToolCallFunction{
			Name: "summary", Arguments: arguments,
		}}},
	}}
	want := 4 + EstimateTokens("summary") + EstimateTokens(arguments)
	if got := estimateMessages(msgs); got != want {
		t.Fatalf("estimateMessages = %d, want %d", got, want)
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
		if SchemaFor(s) == nil || ToolFor(s) == nil {
			t.Errorf("missing schema or tool %s", s)
		}
	}
}
