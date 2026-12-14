package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

func stripCodeFence(s string) string {
	if strings.HasPrefix(s, "```") {
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			s = s[idx+1:]
		}
		if idx := strings.LastIndex(s, "```"); idx >= 0 {
			s = s[:idx]
		}
		s = strings.TrimSpace(s)
	}
	return s
}

// ExtractJSONObject tolerates code fences and leading/trailing noise and
// returns the outermost valid JSON object.
func ExtractJSONObject(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("empty model output")
	}
	s = stripCodeFence(s)
	if json.Valid([]byte(s)) && strings.HasPrefix(s, "{") {
		return s, nil
	}
	start := strings.IndexByte(s, '{')
	if start < 0 {
		return "", errors.New("no JSON object found in model output")
	}
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				candidate := s[start : i+1]
				if json.Valid([]byte(candidate)) {
					return candidate, nil
				}
				return "", errors.New("model output contained malformed JSON")
			}
		}
	}
	return "", errors.New("unterminated JSON object in model output")
}

// maxToolFollowUps limits how many extra conversational turns are attempted
// when the model answers without calling the expected tool.
const maxToolFollowUps = 2

// CompleteJSON asks the model to return structured data by calling the
// function tool defined for schemaName instead of writing a JSON document in
// the reply text. When the model answers without calling the expected tool
// (or calls it with malformed arguments), the exchange is continued with a
// reminder so the model can call the tool properly.
//
// Usage is accumulated across every call that actually reached the provider,
// including discarded attempts, so metering never loses failed attempts. On
// error the returned result is non-nil and carries the usage accumulated so
// far.
func CompleteJSON(ctx context.Context, provider Provider, req ChatRequest, schemaName string) (*ChatResult, string, error) {
	tool := ToolFor(schemaName)
	if tool == nil {
		return &ChatResult{}, "", fmt.Errorf("unknown structured schema %q", schemaName)
	}
	messages := append([]Message(nil), req.Messages...)
	total := Usage{}
	var lastRes *ChatResult
	var lastErr error
	for attempt := 0; attempt <= maxToolFollowUps; attempt++ {
		r := req
		r.Messages = messages
		r.Tools = []Tool{*tool}
		res, err := provider.Chat(ctx, r)
		if err != nil {
			lastErr = err
			break
		}
		if res != nil {
			total.Add(res.Usage)
			lastRes = res
		}
		if res == nil {
			lastErr = errors.New("provider returned empty result")
			break
		}
		var parseErr error
		for _, call := range res.ToolCalls {
			if strings.TrimSpace(call.Function.Name) != tool.Function.Name {
				continue
			}
			obj, perr := toolArgsObject(call.Function.Arguments)
			if perr != nil {
				parseErr = perr
				continue
			}
			res.Usage = total
			return res, obj, nil
		}
		if parseErr != nil {
			lastErr = fmt.Errorf("parse %s tool arguments: %w", tool.Function.Name, parseErr)
		} else {
			lastErr = fmt.Errorf("model did not call tool %q", tool.Function.Name)
		}
		if attempt == maxToolFollowUps {
			break
		}
		if len(res.ToolCalls) > 0 {
			calls := normalizeToolCalls(res.ToolCalls, attempt)
			messages = append(messages, Message{Role: "assistant", Content: res.Content, ToolCalls: calls})
			note := "未调用所需工具，请调用 " + tool.Function.Name + " 工具并按其参数结构返回结果。"
			if parseErr != nil {
				note = tool.Function.Name + " 工具参数不是合法的 JSON 对象，请修正参数后重新调用该工具。"
			}
			messages = append(messages, toolResultMessages(calls, tool.Function.Name, note)...)
		} else if strings.TrimSpace(res.Content) != "" {
			messages = append(messages, Message{Role: "assistant", Content: res.Content})
		}
		messages = append(messages, Message{Role: "user", Content: toolFollowUp(tool.Function.Name)})
	}
	if lastErr == nil {
		lastErr = errors.New("structured tool output failed")
	}
	if lastRes == nil {
		lastRes = &ChatResult{}
	}
	lastRes.Usage = total
	return lastRes, "", lastErr
}

// toolArgsObject parses the arguments of a tool call as a JSON object,
// tolerating code fences or stray text around the object.
func toolArgsObject(raw string) (string, error) {
	s := stripCodeFence(strings.TrimSpace(raw))
	if json.Valid([]byte(s)) && !strings.HasPrefix(s, "{") {
		return "", errors.New("tool arguments must be a JSON object")
	}
	obj, err := ExtractJSONObject(s)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(strings.TrimSpace(obj), "{") {
		return "", errors.New("tool arguments must be a JSON object")
	}
	return obj, nil
}

func normalizeToolCalls(calls []ToolCall, attempt int) []ToolCall {
	out := make([]ToolCall, len(calls))
	for i, c := range calls {
		if c.Type == "" {
			c.Type = "function"
		}
		if c.ID == "" {
			c.ID = fmt.Sprintf("call_%d_%d", attempt+1, i+1)
		}
		out[i] = c
	}
	return out
}

// toolResultMessages answers each emitted tool call so the next turn is a
// valid conversation for providers that require tool results after tool_calls.
func toolResultMessages(calls []ToolCall, expected, note string) []Message {
	msgs := make([]Message, 0, len(calls))
	for _, c := range calls {
		content := note
		if c.Function.Name != expected {
			content = fmt.Sprintf("工具 %s 不可用；请调用 %s 工具。", c.Function.Name, expected)
		}
		raw, _ := json.Marshal(map[string]string{"error": content})
		msgs = append(msgs, Message{Role: "tool", ToolCallID: c.ID, Content: string(raw)})
	}
	return msgs
}

func toolFollowUp(name string) string {
	return fmt.Sprintf("请调用 %s 工具返回结果，不要直接输出 JSON 文本或解释。", name)
}
