package ai

import (
	"errors"
	"strings"
)

// ErrContextTooLong is returned when the target text alone exceeds the model
// context budget; the target is never truncated.
var ErrContextTooLong = errors.New("context too long")

// ContextInput are the layered context pieces described in DESIGN 6.5.
type ContextInput struct {
	ReserveTokens int // system prompt and output reserve accounting
	MaxContext    int
	MaxOutput     int
	Global        string
	Entities      string
	Foreshadowing string
	Recent        string
	TargetLabel   string
	Target        string
}

func trimRunesToTokens(s string, maxTokens int, keepTail bool) string {
	if maxTokens <= 0 {
		return ""
	}
	runes := []rune(s)
	// Approximate by counting tokens per rune (Han 1, other 0.25).
	type cost struct{ r rune }
	total := EstimateTokens(s)
	if total <= maxTokens {
		return s
	}
	acc := 0
	if keepTail {
		start := len(runes)
		for i := len(runes) - 1; i >= 0; i-- {
			c := 1
			if runes[i] < 128 && runes[i] != ' ' {
				c = 0
			}
			if acc+c > maxTokens {
				break
			}
			acc += c
			start = i
		}
		return "…" + string(runes[start:])
	}
	end := 0
	for i := 0; i < len(runes); i++ {
		c := 1
		if runes[i] < 128 && runes[i] != ' ' {
			c = 0
		}
		if acc+c > maxTokens {
			break
		}
		acc += c
		end = i + 1
	}
	return string(runes[:end]) + "…"
}

// TrimToTokens keeps whole leading lines (or whole trailing lines when
// keepTail is true) up to maxTokens; oversized single lines are cut by runes.
func TrimToTokens(s string, maxTokens int, keepTail bool) string {
	s = strings.TrimSpace(s)
	if s == "" || maxTokens <= 0 {
		return ""
	}
	if EstimateTokens(s) <= maxTokens {
		return s
	}
	lines := strings.Split(s, "\n")
	var kept []string
	acc := 0
	if keepTail {
		for i := len(lines) - 1; i >= 0; i-- {
			t := EstimateTokens(lines[i]) + 1
			if acc+t > maxTokens && len(kept) > 0 {
				break
			}
			if t > maxTokens && len(kept) == 0 {
				kept = append([]string{trimRunesToTokens(lines[i], maxTokens, true)}, kept...)
				break
			}
			acc += t
			kept = append([]string{lines[i]}, kept...)
		}
		return "…\n" + strings.Join(kept, "\n")
	}
	for _, line := range lines {
		t := EstimateTokens(line) + 1
		if acc+t > maxTokens && len(kept) > 0 {
			break
		}
		if t > maxTokens && len(kept) == 0 {
			kept = append(kept, trimRunesToTokens(line, maxTokens, false))
			break
		}
		acc += t
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n") + "\n…"
}

// AssembleContext composes layered context for the user message after
// budgeting and trimming lower-priority layers from the bottom up. The target
// layer is never truncated: if it cannot fit, ErrContextTooLong is returned.
func AssembleContext(in ContextInput) (string, error) {
	if in.MaxContext <= 0 {
		in.MaxContext = 32000
	}
	if in.MaxOutput <= 0 {
		in.MaxOutput = 4096
	}
	budget := in.MaxContext - in.MaxOutput - in.ReserveTokens - 512
	if budget < 500 {
		budget = in.MaxContext / 2
	}
	global := strings.TrimSpace(in.Global)
	entities := TrimToTokens(in.Entities, 3000, false)
	foreshadow := TrimToTokens(in.Foreshadowing, 600, false)
	recent := TrimToTokens(in.Recent, 1600, true)
	target := strings.TrimSpace(in.Target)

	fixedTokens := EstimateTokens(global) + EstimateTokens(entities) + EstimateTokens(foreshadow) + EstimateTokens(recent)
	targetTokens := EstimateTokens(target)
	if fixedTokens+targetTokens > budget {
		overflow := fixedTokens + targetTokens - budget
		// Trim order: recent -> entities -> foreshadow (global is kept).
		for _, layer := range []*string{&recent, &entities, &foreshadow} {
			if overflow <= 0 {
				break
			}
			t := EstimateTokens(*layer)
			if t <= overflow {
				*layer = ""
				overflow -= t
			} else {
				*layer = TrimToTokens(*layer, t-overflow, false)
				overflow = 0
			}
		}
	}
	if fixedTokens := EstimateTokens(global) + EstimateTokens(entities) + EstimateTokens(foreshadow) + EstimateTokens(recent); EstimateTokens(target) > 0 && fixedTokens+EstimateTokens(target) > budget {
		return "", ErrContextTooLong
	}
	var b strings.Builder
	if global != "" {
		b.WriteString("【项目背景】\n")
		b.WriteString(global)
		b.WriteString("\n\n")
	}
	if entities != "" {
		b.WriteString("【实体设定、事实与角色】\n")
		b.WriteString(entities)
		b.WriteString("\n\n")
	}
	if foreshadow != "" {
		b.WriteString("【伏笔】\n")
		b.WriteString(foreshadow)
		b.WriteString("\n\n")
	}
	if recent != "" {
		b.WriteString("【近期前文】\n")
		b.WriteString(recent)
		b.WriteString("\n\n")
	}
	label := in.TargetLabel
	if label == "" {
		label = "目标正文"
	}
	b.WriteString("【" + label + "】\n")
	b.WriteString(target)
	return b.String(), nil
}
