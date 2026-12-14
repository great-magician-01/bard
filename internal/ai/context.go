package ai

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// ErrContextTooLong is returned when the target text alone exceeds the model
// context budget; the target is never truncated.
var ErrContextTooLong = errors.New("context too long")

// ErrContextBudgetTooSmall is returned when the configured model window cannot
// even hold the system prompt plus the output reserve. Callers surface this as
// an explicit configuration error instead of silently shrinking the budget.
var ErrContextBudgetTooSmall = errors.New("context budget too small")

const (
	// minContextBudget is the smallest layer budget worth sending.
	minContextBudget = 512
	// minTargetTokens is the smallest remaining target budget worth sending.
	minTargetTokens = 128
	// protocolSlackTokens covers message framing the estimator cannot see.
	protocolSlackTokens = 512
)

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

// ContextBudget returns the token budget available to all context layers after
// the output reserve, the system prompt reserve and protocol slack. It returns
// ErrContextBudgetTooSmall when the window cannot fit those fixed costs.
func ContextBudget(maxContext, maxOutput, reserve int) (int, error) {
	if maxContext <= 0 {
		maxContext = 32000
	}
	if maxOutput <= 0 {
		maxOutput = 4096
	}
	if reserve < 0 {
		reserve = 0
	}
	budget := maxContext - maxOutput - reserve - protocolSlackTokens
	if budget < minContextBudget {
		return 0, fmt.Errorf("%w: 上下文 %d tokens，输出预留 %d，系统提示 %d",
			ErrContextBudgetTooSmall, maxContext, maxOutput, reserve)
	}
	return budget, nil
}

// runeTokenUnits reports one rune's cost in quarter tokens so trimming uses
// exactly the same accounting as EstimateTokens (Han 4, everything else 1).
func runeTokenUnits(r rune) int {
	if unicode.Is(unicode.Han, r) {
		return 4
	}
	return 1
}

func trimRunesToTokens(s string, maxTokens int, keepTail bool) string {
	if maxTokens <= 0 {
		return ""
	}
	if EstimateTokens(s) <= maxTokens {
		return s
	}
	runes := []rune(s)
	// Budget in quarter tokens, minus one token for the ellipsis marker.
	budget := maxTokens * 4
	if budget > 4 {
		budget -= 4
	}
	acc := 0
	if keepTail {
		start := len(runes)
		for i := len(runes) - 1; i >= 0; i-- {
			c := runeTokenUnits(runes[i])
			if acc+c > budget {
				break
			}
			acc += c
			start = i
		}
		return "…" + string(runes[start:])
	}
	end := 0
	for i := 0; i < len(runes); i++ {
		c := runeTokenUnits(runes[i])
		if acc+c > budget {
			break
		}
		acc += c
		end = i + 1
	}
	return string(runes[:end]) + "…"
}

// TrimToTokens keeps whole leading lines (or whole trailing lines when
// keepTail is true) up to maxTokens; oversized single lines are cut by runes.
// The result never estimates above maxTokens by more than the ellipsis marker,
// because line and rune accounting both follow EstimateTokens.
func TrimToTokens(s string, maxTokens int, keepTail bool) string {
	s = strings.TrimSpace(s)
	if s == "" || maxTokens <= 0 {
		return ""
	}
	if EstimateTokens(s) <= maxTokens {
		return s
	}
	// Leave one token for the ellipsis marker appended below.
	limit := maxTokens
	if limit > 1 {
		limit--
	}
	lines := strings.Split(s, "\n")
	var kept []string
	acc := 0
	if keepTail {
		for i := len(lines) - 1; i >= 0; i-- {
			line := lines[i]
			t := EstimateTokens(line)
			if len(kept) > 0 {
				t++ // joining newline
			}
			if acc+t > limit && len(kept) > 0 {
				break
			}
			if acc+t > limit {
				kept = append([]string{trimRunesToTokens(line, limit, true)}, kept...)
				break
			}
			acc += t
			kept = append([]string{line}, kept...)
		}
		return "…\n" + strings.Join(kept, "\n")
	}
	for _, line := range lines {
		t := EstimateTokens(line)
		if len(kept) > 0 {
			t++ // joining newline
		}
		if acc+t > limit && len(kept) > 0 {
			break
		}
		if acc+t > limit {
			kept = append(kept, trimRunesToTokens(line, limit, false))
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
// An impossible budget (system prompt plus output reserve already exceed the
// window) is reported as ErrContextBudgetTooSmall instead of being guessed.
func AssembleContext(in ContextInput) (string, error) {
	budget, err := ContextBudget(in.MaxContext, in.MaxOutput, in.ReserveTokens)
	if err != nil {
		return "", err
	}
	global := strings.TrimSpace(in.Global)
	entities := TrimToTokens(in.Entities, 3000, false)
	foreshadow := TrimToTokens(in.Foreshadowing, 600, false)
	recent := TrimToTokens(in.Recent, 1600, true)
	target := strings.TrimSpace(in.Target)

	fixedTokens := func() int {
		return EstimateTokens(global) + EstimateTokens(entities) + EstimateTokens(foreshadow) + EstimateTokens(recent)
	}
	if fixedTokens()+EstimateTokens(target) > budget {
		overflow := fixedTokens() + EstimateTokens(target) - budget
		// Trim order: recent -> entities -> foreshadow (global is kept). The
		// recent layer is trimmed from the tail like its first pass, so the
		// context closest to the target survives.
		layers := []struct {
			text     *string
			keepTail bool
		}{
			{&recent, true},
			{&entities, false},
			{&foreshadow, false},
		}
		for _, layer := range layers {
			if overflow <= 0 {
				break
			}
			t := EstimateTokens(*layer.text)
			if t <= overflow {
				*layer.text = ""
				overflow -= t
			} else {
				*layer.text = TrimToTokens(*layer.text, t-overflow, layer.keepTail)
				overflow = 0
			}
		}
	}
	if EstimateTokens(target) > 0 && fixedTokens()+EstimateTokens(target) > budget {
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

// FitTargetToContext trims in.Target so AssembleContext can fit it after the
// global layer (the other layers may still be trimmed by AssembleContext). It
// is the explicit fallback for callers whose target is summarised instead of
// analysed verbatim; callers that must never truncate the target keep using
// AssembleContext directly and surface ErrContextTooLong.
func FitTargetToContext(in ContextInput) (string, error) {
	budget, err := ContextBudget(in.MaxContext, in.MaxOutput, in.ReserveTokens)
	if err != nil {
		return "", err
	}
	remaining := budget - EstimateTokens(strings.TrimSpace(in.Global))
	if remaining < minTargetTokens {
		return "", fmt.Errorf("%w: 目标层剩余预算 %d tokens", ErrContextBudgetTooSmall, remaining)
	}
	return TrimToTokens(strings.TrimSpace(in.Target), remaining, false), nil
}
