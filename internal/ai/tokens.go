package ai

import "unicode"

// EstimateTokens approximates Chinese as 1 token per rune and other text as
// 1 token per 4 runes.
func EstimateTokens(s string) int {
	han, other := 0, 0
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			han++
		} else {
			other++
		}
	}
	return han + (other+3)/4
}

func estimateMessages(msgs []Message) int {
	total := 0
	for _, m := range msgs {
		total += EstimateTokens(m.Content) + estimateToolCalls(m.ToolCalls) + 4
	}
	return total
}

func estimateToolCalls(calls []ToolCall) int {
	total := 0
	for _, call := range calls {
		total += EstimateTokens(call.Function.Name) + EstimateTokens(call.Function.Arguments)
	}
	return total
}
