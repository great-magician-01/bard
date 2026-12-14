package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// OpenAIClient talks to OpenAI-compatible /chat/completions endpoints.
type OpenAIClient struct {
	httpClient *http.Client
}

// NewOpenAIClient builds a client; per-call timeouts come from contexts.
func NewOpenAIClient() *OpenAIClient {
	return &OpenAIClient{httpClient: &http.Client{}}
}

type openAIRequest struct {
	Model         string         `json:"model"`
	Messages      []Message      `json:"messages"`
	Temperature   float64        `json:"temperature"`
	MaxTokens     int            `json:"max_tokens,omitempty"`
	Stream        bool           `json:"stream,omitempty"`
	StreamOptions map[string]any `json:"stream_options,omitempty"`
	ResponseFmt   map[string]any `json:"response_format,omitempty"`
}

type openAIUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

type openAIResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *openAIUsage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error"`
}

func buildOpenAIRequest(req ChatRequest) openAIRequest {
	body := openAIRequest{
		Model: req.Model, Messages: req.Messages, Temperature: req.Temperature,
		MaxTokens: req.MaxTokens, Stream: req.Stream,
	}
	if req.Stream {
		body.StreamOptions = map[string]any{"include_usage": true}
	}
	switch req.JSONMode {
	case "json_object":
		body.ResponseFmt = map[string]any{"type": "json_object"}
	case "json_schema":
		if req.JSONSchema != nil {
			body.ResponseFmt = map[string]any{
				"type": "json_schema",
				"json_schema": map[string]any{
					"name":   req.JSONSchema.Name,
					"strict": true,
					"schema": req.JSONSchema.Schema,
				},
			}
		}
	}
	return body
}

func (c *OpenAIClient) post(ctx context.Context, baseURL, apiKey string, body openAIRequest) (*http.Response, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	url := strings.TrimRight(baseURL, "/") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, &ProviderError{Status: 0, Message: err.Error(), Cause: err}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, &ProviderError{Status: 0, Message: err.Error(), Cause: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
		pe := &ProviderError{Status: resp.StatusCode, Message: strings.TrimSpace(string(errBody))}
		var parsed openAIResponse
		if json.Unmarshal(errBody, &parsed) == nil && parsed.Error != nil && parsed.Error.Message != "" {
			pe.Message = parsed.Error.Message
			pe.Code = parsed.Error.Type
		}
		if pe.Message == "" {
			pe.Message = http.StatusText(resp.StatusCode)
		}
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			if secs, err := strconv.Atoi(ra); err == nil {
				pe.RetryAfter = time.Duration(secs) * time.Second
			}
		}
		return nil, pe
	}
	return resp, nil
}

// Chat executes one non-streaming completion.
func (c *OpenAIClient) Chat(ctx context.Context, req ChatRequest) (*ChatResult, error) {
	body := buildOpenAIRequest(req)
	body.Stream = false
	body.StreamOptions = nil
	resp, err := c.post(ctx, req.BaseURL, req.APIKey, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return nil, &ProviderError{Status: 0, Message: err.Error(), Cause: err}
	}
	var parsed openAIResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, &ProviderError{Status: 0, Message: "invalid provider response: " + err.Error()}
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return nil, &ProviderError{Status: 0, Message: parsed.Error.Message}
	}
	if len(parsed.Choices) == 0 {
		return nil, &ProviderError{Status: 0, Message: "provider returned no choices"}
	}
	result := &ChatResult{
		Content:      parsed.Choices[0].Message.Content,
		FinishReason: parsed.Choices[0].FinishReason,
	}
	if parsed.Usage != nil && (parsed.Usage.PromptTokens > 0 || parsed.Usage.CompletionTokens > 0) {
		result.Usage = Usage{TokensIn: parsed.Usage.PromptTokens, TokensOut: parsed.Usage.CompletionTokens}
	} else {
		result.Usage = Usage{TokensIn: estimateMessages(req.Messages), TokensOut: EstimateTokens(result.Content), Estimated: true}
	}
	return result, nil
}

// ChatStream executes a streaming completion and forwards content deltas.
func (c *OpenAIClient) ChatStream(ctx context.Context, req ChatRequest, onDelta func(string) error) (*ChatResult, error) {
	body := buildOpenAIRequest(req)
	body.Stream = true
	resp, err := c.post(ctx, req.BaseURL, req.APIKey, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var content strings.Builder
	var usage *openAIUsage
	finishReason := ""
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			break
		}
		var chunk openAIResponse
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return nil, &ProviderError{Status: 0, Message: chunk.Error.Message}
		}
		if chunk.Usage != nil {
			usage = chunk.Usage
		}
		for _, choice := range chunk.Choices {
			if choice.FinishReason != "" {
				finishReason = choice.FinishReason
			}
			text := choice.Delta.Content
			if text == "" && content.Len() == 0 && choice.Message.Content != "" {
				text = choice.Message.Content // server ignored stream=true
			}
			if text != "" {
				content.WriteString(text)
				if onDelta != nil {
					if err := onDelta(text); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, &ProviderError{Status: 0, Message: err.Error(), Cause: err}
	}
	result := &ChatResult{Content: content.String(), FinishReason: finishReason}
	if usage != nil && (usage.PromptTokens > 0 || usage.CompletionTokens > 0) {
		result.Usage = Usage{TokensIn: usage.PromptTokens, TokensOut: usage.CompletionTokens}
	} else {
		result.Usage = Usage{TokensIn: estimateMessages(req.Messages), TokensOut: EstimateTokens(result.Content), Estimated: true}
	}
	if strings.TrimSpace(result.Content) == "" {
		var pe *ProviderError
		if errors.As(err, &pe) {
			return result, err
		}
		return result, &ProviderError{Status: 0, Message: "provider returned empty stream"}
	}
	return result, nil
}
