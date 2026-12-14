package ai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// Message is one chat message.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// JSONSchema describes a response_format json_schema payload.
type JSONSchema struct {
	Name   string
	Schema map[string]any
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
	// JSONMode is "", "json_object" or "json_schema".
	JSONMode   string
	JSONSchema *JSONSchema
	Stream     bool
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
