package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// Message is one chat message. ToolCalls is set on assistant messages that
// request tools; ToolCallID ties a tool result message back to its call.
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

// ToolSchema describes a structured task's output contract exposed to the
// model as a function tool.
type ToolSchema struct {
	Name        string
	Description string
	Schema      map[string]any
}

// Tool is an OpenAI-compatible function tool definition.
type Tool struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ToolFunction describes the callable function of a tool.
type ToolFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

// ToolCall is one function call emitted by the model.
type ToolCall struct {
	ID       string           `json:"id,omitempty"`
	Type     string           `json:"type,omitempty"`
	Function ToolCallFunction `json:"function"`
}

// ToolCallFunction holds the called function name and its raw JSON arguments.
type ToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// UnmarshalJSON accepts arguments as either the standard JSON-encoded string
// or, defensively, an inline JSON object returned by some compatible servers.
func (f *ToolCallFunction) UnmarshalJSON(data []byte) error {
	var raw struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	f.Name = raw.Name
	f.Arguments = ""
	if len(raw.Arguments) == 0 || string(raw.Arguments) == "null" {
		return nil
	}
	if raw.Arguments[0] == '"' {
		return json.Unmarshal(raw.Arguments, &f.Arguments)
	}
	f.Arguments = string(raw.Arguments)
	return nil
}

// ChatRequest is a provider-agnostic chat completion request. BaseURL and
// APIKey are transport settings and are never serialized.
type ChatRequest struct {
	BaseURL     string `json:"-"`
	APIKey      string `json:"-"`
	Model       string
	Messages    []Message
	Temperature float64
	MaxTokens   int
	Tools       []Tool
	ToolChoice  any
	Stream      bool
}

// Usage reports token usage; Estimated is true when the provider omitted it.
type Usage struct {
	TokensIn  int
	TokensOut int
	Estimated bool
}

// Add accumulates other into u, keeping the estimated marker sticky.
func (u *Usage) Add(other Usage) {
	u.TokensIn += other.TokensIn
	u.TokensOut += other.TokensOut
	u.Estimated = u.Estimated || other.Estimated
}

// Empty reports whether no tokens were metered.
func (u Usage) Empty() bool { return u.TokensIn == 0 && u.TokensOut == 0 }

// ChatResult is a completed chat response.
type ChatResult struct {
	Content      string
	ToolCalls    []ToolCall
	Usage        Usage
	FinishReason string
}

// Provider is the model client abstraction.
type Provider interface {
	Chat(ctx context.Context, req ChatRequest) (*ChatResult, error)
	ChatStream(ctx context.Context, req ChatRequest, onDelta func(string) error) (*ChatResult, error)
}

// ProviderError carries HTTP status and retry hints from a provider call.
type ProviderError struct {
	Status     int
	Code       string
	Message    string
	RetryAfter time.Duration
	Cause      error
}

func (e *ProviderError) Error() string {
	if e.Status == 0 {
		return fmt.Sprintf("ai provider: %s", e.Message)
	}
	return fmt.Sprintf("ai provider (HTTP %d): %s", e.Status, e.Message)
}

func (e *ProviderError) Unwrap() error { return e.Cause }

// Retryable reports whether a provider error should be retried by the queue.
func (e *ProviderError) Retryable() bool {
	if e.Status == 0 {
		return !errors.Is(e.Cause, context.Canceled) && (errors.Is(e.Cause, context.DeadlineExceeded) || e.Cause == nil)
	}
	return e.Status == http.StatusTooManyRequests || e.Status == http.StatusRequestTimeout || e.Status >= 500
}

// IsRetryable classifies an error for worker retry decisions.
func IsRetryable(err error) bool {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe.Retryable()
	}
	return false
}

// ErrorStatus extracts an HTTP status from a provider error, or 0.
func ErrorStatus(err error) int {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe.Status
	}
	return 0
}
