package plot

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSchedulerCoalescesBurst(t *testing.T) {
	var mu sync.Mutex
	runs := 0
	started := make(chan struct{}, 8)
	s := newValidationScheduler(40*time.Millisecond, time.Second, func(context.Context, uuid.UUID) error {
		mu.Lock()
		runs++
		mu.Unlock()
		started <- struct{}{}
		return nil
	}, nil)

	id := uuid.New()
	for i := 0; i < 5; i++ {
		s.schedule(id)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("scheduled revalidation never ran")
	}
	s.wait()
	mu.Lock()
	defer mu.Unlock()
	if runs != 1 {
		t.Fatalf("runs = %d, want 1 (burst must coalesce)", runs)
	}
}

func TestSchedulerRunsAgainForChangesDuringRun(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	var mu sync.Mutex
	runs := 0
	s := newValidationScheduler(0, time.Second, func(context.Context, uuid.UUID) error {
		mu.Lock()
		runs++
		n := runs
		mu.Unlock()
		started <- struct{}{}
		if n == 1 {
			<-release
		}
		return nil
	}, nil)

	id := uuid.New()
	s.schedule(id)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first run never started")
	}
	// Both requests arrive while the first run holds the project.
	s.schedule(id)
	s.schedule(id)
	close(release)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("changes made during a run must trigger a follow-up run")
	}
	s.wait()
	mu.Lock()
	defer mu.Unlock()
	if runs != 2 {
		t.Fatalf("runs = %d, want 2 (one run plus one merged follow-up)", runs)
	}
}

func TestSchedulerRecoversFromPanic(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	s := newValidationScheduler(0, time.Second, func(context.Context, uuid.UUID) error {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			panic("validation exploded")
		}
		return nil
	}, nil)
	s.pause = func(time.Duration) {}

	s.schedule(uuid.New())
	s.wait()

	mu.Lock()
	defer mu.Unlock()
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (panic must be recovered and retried)", calls)
	}
}

func TestSchedulerRetriesWithBoundedBackoff(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	var delays []time.Duration
	s := newValidationScheduler(0, time.Second, func(context.Context, uuid.UUID) error {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls < 3 {
			return errors.New("transient")
		}
		return nil
	}, func(error) {})
	s.retryBase = 10 * time.Millisecond
	s.retryMax = 15 * time.Millisecond
	s.maxRetries = 3
	s.pause = func(d time.Duration) {
		mu.Lock()
		delays = append(delays, d)
		mu.Unlock()
	}

	s.schedule(uuid.New())
	s.wait()

	mu.Lock()
	defer mu.Unlock()
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
	if len(delays) != 2 || delays[0] != 10*time.Millisecond || delays[1] != 15*time.Millisecond {
		t.Fatalf("backoff delays = %v, want [10ms 15ms]", delays)
	}
}

func TestSchedulerStopsAfterRetryBudget(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	reported := 0
	s := newValidationScheduler(0, time.Second, func(context.Context, uuid.UUID) error {
		mu.Lock()
		calls++
		mu.Unlock()
		return errors.New("down")
	}, func(error) {
		mu.Lock()
		reported++
		mu.Unlock()
	})
	s.maxRetries = 2
	s.pause = func(time.Duration) {}

	s.schedule(uuid.New())
	s.wait()

	mu.Lock()
	defer mu.Unlock()
	if calls != 3 {
		t.Fatalf("calls = %d, want 3 (one attempt plus two retries)", calls)
	}
	if reported != 3 {
		t.Fatalf("reported = %d, want one error per attempt", reported)
	}
}

func TestSchedulerAcceptsNewRunAfterFailure(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	s := newValidationScheduler(0, time.Second, func(context.Context, uuid.UUID) error {
		mu.Lock()
		calls++
		mu.Unlock()
		return errors.New("down")
	}, nil)
	s.maxRetries = 0
	s.pause = func(time.Duration) {}

	id := uuid.New()
	s.schedule(id)
	s.wait()
	s.schedule(id)
	s.wait()

	mu.Lock()
	defer mu.Unlock()
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (a failed run must not wedge the project)", calls)
	}
}

func TestSchedulerSeparatesProjects(t *testing.T) {
	var mu sync.Mutex
	runs := map[uuid.UUID]int{}
	done := make(chan struct{}, 8)
	s := newValidationScheduler(0, time.Second, func(_ context.Context, id uuid.UUID) error {
		mu.Lock()
		runs[id]++
		total := 0
		for _, n := range runs {
			total += n
		}
		mu.Unlock()
		if total >= 2 {
			done <- struct{}{}
		}
		return nil
	}, nil)

	a, b := uuid.New(), uuid.New()
	s.schedule(a)
	s.schedule(b)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("each project must get its own run")
	}
	s.wait()
	mu.Lock()
	defer mu.Unlock()
	if runs[a] != 1 || runs[b] != 1 {
		t.Fatalf("runs = %#v, want one per project", runs)
	}
}
