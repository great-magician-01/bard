package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/great-magician-01/bard/internal/entity"
)

func TestCompleteJSONAccumulatesUsageAcrossModes(t *testing.T) {
	fp := &fakeProvider{fn: func(req ChatRequest) (*ChatResult, error) {
		switch req.JSONMode {
		case "json_schema":
			return &ChatResult{Content: "not json", Usage: Usage{TokensIn: 10, TokensOut: 5}}, nil
		case "json_object":
			return &ChatResult{Content: "still not json", Usage: Usage{TokensIn: 20, TokensOut: 7}}, nil
		default:
			return &ChatResult{Content: `{"ok":true}`, Usage: Usage{TokensIn: 30, TokensOut: 9}}, nil
		}
	}}
	res, raw, err := CompleteJSON(context.Background(), fp, ChatRequest{Model: "m"},
		entity.Capabilities{JSONSchema: true}, "extract")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if raw != `{"ok":true}` {
		t.Fatalf("raw = %q", raw)
	}
	if res.Usage.TokensIn != 60 || res.Usage.TokensOut != 21 {
		t.Fatalf("usage = %d/%d, want 60/21", res.Usage.TokensIn, res.Usage.TokensOut)
	}
}

func TestCompleteJSONReturnsUsageOnFailure(t *testing.T) {
	fp := &fakeProvider{fn: func(req ChatRequest) (*ChatResult, error) {
		switch req.JSONMode {
		case "json_schema":
			return &ChatResult{Content: "not json", Usage: Usage{TokensIn: 12, TokensOut: 3}}, nil
		default:
			return nil, &ProviderError{Status: 429, Message: "rate limited"}
		}
	}}
	res, _, err := CompleteJSON(context.Background(), fp, ChatRequest{Model: "m"},
		entity.Capabilities{JSONSchema: true}, "extract")
	if err == nil || !IsRetryable(err) {
		t.Fatalf("expected retryable error, got %v", err)
	}
	if res == nil || res.Usage.TokensIn != 12 || res.Usage.TokensOut != 3 {
		t.Fatalf("failed call must still report usage, got %+v", res)
	}
}

func TestExtractFailureState(t *testing.T) {
	cases := []struct {
		name         string
		err          error
		attempts     int
		maxAttempts  int
		shuttingDown bool
		want         string
	}{
		{"retryable below limit", &ProviderError{Status: 429, Message: "rate"}, 1, 3, false, entity.AnalysisQueued},
		{"retryable at limit", &ProviderError{Status: 429, Message: "rate"}, 3, 3, false, entity.AnalysisFailed},
		{"non retryable", &ProviderError{Status: 400, Message: "bad request"}, 1, 3, false, entity.AnalysisFailed},
		{"call timeout", context.DeadlineExceeded, 2, 3, false, entity.AnalysisQueued},
		{"call timeout at limit", context.DeadlineExceeded, 3, 3, false, entity.AnalysisFailed},
		{"bare cancel below limit", context.Canceled, 1, 3, false, entity.AnalysisQueued},
		{"bare cancel at limit", context.Canceled, 3, 3, false, entity.AnalysisFailed},
		{"shutdown release", context.Canceled, 3, 3, true, entity.AnalysisQueued},
		{"success", nil, 1, 3, false, ""},
	}
	for _, c := range cases {
		if got := extractFailureState(c.err, c.attempts, c.maxAttempts, c.shuttingDown); got != c.want {
			t.Errorf("%s: state = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSemaphoreHonorsContext(t *testing.T) {
	sem := newSemaphore(1)
	if err := sem.acquire(context.Background()); err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := sem.acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked acquire = %v, want deadline exceeded", err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	if err := sem.acquire(ctx2); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled acquire = %v, want context canceled", err)
	}
	sem.release()
	if err := sem.acquire(context.Background()); err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	sem.release()
	sem.release() // extra release must not panic or unbalance the semaphore
	if sem.size() != 1 || len(sem.tokens) != 0 {
		t.Fatalf("semaphore unbalanced: size=%d inuse=%d", sem.size(), len(sem.tokens))
	}
}

func TestProfileSemaphoreFollowsConcurrencySetting(t *testing.T) {
	svc := &Service{}
	profile := &entity.ModelProfile{ID: uuid.New(), Capabilities: entity.Capabilities{Concurrency: 2}}
	a := svc.profileSemaphore(profile)
	b := svc.profileSemaphore(profile)
	if a != b {
		t.Fatal("same profile and concurrency must share one limiter")
	}
	if a.size() != 2 {
		t.Fatalf("size = %d, want 2", a.size())
	}
	profile.Capabilities.Concurrency = 5
	c := svc.profileSemaphore(profile)
	if c == a || c.size() != 5 {
		t.Fatalf("concurrency change must use a new limiter, size = %d", c.size())
	}
	zero := &entity.ModelProfile{ID: uuid.New()}
	if got := svc.profileSemaphore(zero).size(); got != 1 {
		t.Fatalf("zero concurrency size = %d, want 1", got)
	}
}

func TestUsageAdd(t *testing.T) {
	u := Usage{TokensIn: 3, TokensOut: 4}
	u.Add(Usage{TokensIn: 1, TokensOut: 2, Estimated: true})
	if u.TokensIn != 4 || u.TokensOut != 6 || !u.Estimated {
		t.Fatalf("usage = %+v", u)
	}
	if (Usage{}).Empty() != true || u.Empty() {
		t.Fatal("Empty reporting is wrong")
	}
}

func TestTrimToTokensKeepsASCIIConsistentWithEstimate(t *testing.T) {
	text := strings.Repeat("abcdefghij", 500) // 5000 ASCII runes, 1250 tokens
	out := TrimToTokens(text, 100, false)
	if EstimateTokens(out) > 100 {
		t.Fatalf("trimmed tokens = %d, want <= 100", EstimateTokens(out))
	}
	if runes := len([]rune(out)); runes > 420 {
		t.Fatalf("trimmed length = %d runes, budget not applied", runes)
	}
	tail := TrimToTokens(text, 60, true)
	if EstimateTokens(tail) > 60 {
		t.Fatalf("tail tokens = %d, want <= 60", EstimateTokens(tail))
	}
}

func TestAssembleContextRejectsTinyBudget(t *testing.T) {
	_, err := AssembleContext(ContextInput{MaxContext: 1200, MaxOutput: 900, ReserveTokens: 300, Target: "短文"})
	if !errors.Is(err, ErrContextBudgetTooSmall) {
		t.Fatalf("err = %v, want ErrContextBudgetTooSmall", err)
	}
}

func TestAssembleContextRejectsOversizedASCIITarget(t *testing.T) {
	target := strings.Repeat("a", 40000) // 10000 tokens, far over budget
	_, err := AssembleContext(ContextInput{MaxContext: 4000, MaxOutput: 500, Target: target})
	if !errors.Is(err, ErrContextTooLong) {
		t.Fatalf("err = %v, want ErrContextTooLong", err)
	}
}

func TestFitTargetToContextRespectsBudget(t *testing.T) {
	in := ContextInput{MaxContext: 4000, MaxOutput: 500, Global: "项目背景", Target: strings.Repeat("字", 5000)}
	trimmed, err := FitTargetToContext(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	budget, _ := ContextBudget(in.MaxContext, in.MaxOutput, in.ReserveTokens)
	if got := EstimateTokens(trimmed); got > budget {
		t.Fatalf("trimmed target = %d tokens, budget = %d", got, budget)
	}
}

func TestTrimToTokensKeepsWholeLines(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 60; i++ {
		b.WriteString("第一行正文内容最多再写一点")
		b.WriteString(string(rune(10)))
	}
	out := TrimToTokens(b.String(), 80, false)
	if got := EstimateTokens(out); got > 80 {
		t.Fatalf("trimmed tokens = %d, want <= 80", got)
	}
	if strings.Count(out, "第一行正文内容最多再写一点") < 2 {
		t.Fatalf("multi-line text must keep whole lines, got %q", out)
	}
	if !strings.HasSuffix(out, "…") {
		t.Fatalf("trimmed text must be marked: %q", out)
	}
	tail := TrimToTokens(b.String(), 80, true)
	if strings.Count(tail, "第一行正文内容最多再写一点") < 2 {
		t.Fatalf("tail trim must keep whole lines, got %q", tail)
	}
	if !strings.HasPrefix(tail, "…") {
		t.Fatalf("tail trim must be marked: %q", tail)
	}
}

func TestAssembleContextTrimsRecentFromTail(t *testing.T) {
	var recent strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&recent, "第%d段前文内容\n", i)
	}
	in := ContextInput{
		MaxContext: 4000, MaxOutput: 500,
		Global: "项目背景",
		Recent: recent.String(),
		Target: strings.Repeat("正", 1780),
	}
	out, err := AssembleContext(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "第199段前文内容") {
		t.Fatal("recent layer must keep its tail (newest context) when trimmed")
	}
	if strings.Contains(out, "第0段前文内容") {
		t.Fatal("recent layer must drop its oldest lines when trimmed")
	}
}

func TestRunAssistCompletionHonorsStreamSetting(t *testing.T) {
	fp := &fakeProvider{fn: func(req ChatRequest) (*ChatResult, error) {
		if req.Stream {
			t.Error("non-streaming profiles must not request stream=true")
		}
		return &ChatResult{Content: "完整内容", Usage: Usage{TokensIn: 5, TokensOut: 6}}, nil
	}}
	var chunks []string
	emit := func(s string) error {
		chunks = append(chunks, s)
		return nil
	}
	res, text, err := runAssistCompletion(context.Background(), fp, ChatRequest{Model: "m"}, false, emit)
	if err != nil {
		t.Fatalf("non-streaming completion: %v", err)
	}
	if text != "完整内容" || res == nil || res.Usage.TokensIn != 5 || res.Usage.TokensOut != 6 {
		t.Fatalf("text = %q res = %+v", text, res)
	}
	if len(chunks) != 1 || chunks[0] != "完整内容" {
		t.Fatalf("non-streaming emit = %v, want one full chunk", chunks)
	}

	chunks = nil
	res2, text2, err2 := runAssistCompletion(context.Background(), fp, ChatRequest{Model: "m"}, true, emit)
	if err2 != nil {
		t.Fatalf("streaming completion: %v", err2)
	}
	if res2 == nil || text2 != "chunk" {
		t.Fatalf("text = %q res = %+v", text2, res2)
	}
	if len(chunks) != 1 || chunks[0] != "chunk" {
		t.Fatalf("streaming emit = %v", chunks)
	}
}
