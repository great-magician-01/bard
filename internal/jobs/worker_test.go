package jobs

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestWorkerPersistRetriesTransientFailures(t *testing.T) {
	w := &Worker{}
	calls := 0
	err := w.persist("test", uuid.New(), func(ctx context.Context) error {
		calls++
		if calls < persistAttempts {
			return errors.New("transient")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("persist = %v, want nil", err)
	}
	if calls != persistAttempts {
		t.Fatalf("calls = %d, want %d", calls, persistAttempts)
	}
}

func TestWorkerPersistReportsPermanentFailure(t *testing.T) {
	w := &Worker{}
	calls := 0
	boom := errors.New("db down")
	err := w.persist("test", uuid.New(), func(ctx context.Context) error {
		calls++
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("persist = %v, want the original error", err)
	}
	if calls != persistAttempts {
		t.Fatalf("calls = %d, want %d", calls, persistAttempts)
	}
}

func TestSleepCtxHonorsCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if sleepCtx(ctx, time.Second) {
		t.Fatal("sleepCtx must report cancellation")
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("sleepCtx blocked for %v after cancel", elapsed)
	}
}

func TestRetryableErrorClassification(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain error", errors.New("boom"), false},
		{"retryable provider error", providerError{retryable: true}, true},
		{"permanent provider error", providerError{retryable: false}, false},
		{"bare cancel", context.Canceled, true},
		{"bare deadline", context.DeadlineExceeded, true},
		{"wrapped cancel", fmt.Errorf("model call: %w", context.Canceled), true},
	}
	for _, c := range cases {
		if got := RetryableError(c.err); got != c.want {
			t.Errorf("%s: RetryableError = %v, want %v", c.name, got, c.want)
		}
	}
}

// providerError mimics *ai.ProviderError without importing the package.
type providerError struct{ retryable bool }

func (e providerError) Error() string   { return "provider error" }
func (e providerError) Retryable() bool { return e.retryable }

func TestFinishOutcomeFor(t *testing.T) {
	boom := errors.New("boom")
	canceled := context.Canceled
	cases := []struct {
		name   string
		ctxErr error
		runErr error
		want   finishOutcome
	}{
		{"success", nil, nil, finishComplete},
		{"failure", nil, boom, finishFail},
		{"shutdown after success", canceled, nil, finishRelease},
		{"shutdown after failure", canceled, boom, finishRelease},
	}
	for _, c := range cases {
		if got := finishOutcomeFor(c.ctxErr, c.runErr); got != c.want {
			t.Errorf("%s: outcome = %v, want %v", c.name, got, c.want)
		}
	}
}
