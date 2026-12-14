package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/great-magician-01/bard/internal/entity"
)

// ExtractJSONObject tolerates code fences and leading/trailing noise and
// returns the outermost valid JSON object.
func ExtractJSONObject(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("empty model output")
	}
	if strings.HasPrefix(s, "```") {
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			s = s[idx+1:]
		}
		if idx := strings.LastIndex(s, "```"); idx >= 0 {
			s = s[:idx]
		}
		s = strings.TrimSpace(s)
	}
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

// CompleteJSON requests structured JSON with three-level degradation:
// json_schema -> json_object -> prompt-constrained plain completion.
//
// Usage is accumulated across every call that actually reached the provider,
// including calls that were later discarded because the payload failed to
// parse, so metering never loses degraded or failed attempts. On error the
// returned result is non-nil and carries the usage accumulated so far.
func CompleteJSON(ctx context.Context, provider Provider, req ChatRequest, caps entity.Capabilities, schemaName string) (*ChatResult, string, error) {
	var modes []string
	if caps.JSONSchema && schemaName != "" {
		modes = append(modes, "json_schema")
	}
	modes = append(modes, "json_object", "plain")

	var lastErr error
	total := Usage{}
	var lastRes *ChatResult
	for _, mode := range modes {
		r := req
		r.JSONMode = mode
		if mode == "json_schema" {
			r.JSONSchema = SchemaFor(schemaName)
			if r.JSONSchema == nil {
				continue
			}
		} else {
			r.JSONSchema = nil
		}
		if mode == "plain" {
			msgs := append([]Message{}, req.Messages...)
			msgs = append(msgs, Message{Role: "user", Content: "请严格只输出一个合法的 JSON 对象，不要输出代码围栏、前后缀或任何解释文字。"})
			r.Messages = msgs
		}
		res, err := provider.Chat(ctx, r)
		if err != nil {
			lastErr = err
			status := ErrorStatus(err)
			if status == 400 || status == 404 || status == 422 || status == 415 {
				continue // provider rejected this response_format; degrade
			}
			break
		}
		if res != nil {
			total.Add(res.Usage)
			lastRes = res
		}
		obj, perr := ExtractJSONObject(res.Content)
		if perr == nil {
			res.Usage = total
			return res, obj, nil
		}
		lastErr = fmt.Errorf("parse model JSON: %w", perr)
	}
	if lastErr == nil {
		lastErr = errors.New("structured output failed")
	}
	if lastRes == nil {
		lastRes = &ChatResult{}
	}
	lastRes.Usage = total
	return lastRes, "", lastErr
}
