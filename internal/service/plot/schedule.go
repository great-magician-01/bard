package plot

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	// revalidateDebounce absorbs a burst of changes into one validation run.
	revalidateDebounce = 500 * time.Millisecond
	// revalidateTimeout bounds one background attempt.
	revalidateTimeout = 2 * time.Minute
	// Failed attempts back off exponentially up to a cap and a bounded number
	// of retries: a transient outage is retried instead of silently dropping the
	// work, while a poisoned project cannot hot loop forever.
	revalidateRetryBase  = 500 * time.Millisecond
	revalidateRetryMax   = 30 * time.Second
	revalidateMaxRetries = 4
)

// validationScheduler coalesces project revalidation requests. At most one
// goroutine runs per project, a burst of changes collapses into a single run
// after the debounce window, and a request that arrives during a run triggers
// exactly one follow-up run, so the latest change is never dropped and saves
// never spawn a goroutine each.
type validationScheduler struct {
	mu         sync.Mutex
	runs       map[uuid.UUID]*scheduledRun
	debounce   time.Duration
	timeout    time.Duration
	retryBase  time.Duration
	retryMax   time.Duration
	maxRetries int
	run        func(context.Context, uuid.UUID) error
	onError    func(error)
	pause      func(time.Duration)
	wg         sync.WaitGroup
}

type scheduledRun struct {
	running bool
	// debouncing marks the window before the first run: requests that arrive
	// there are already covered by the upcoming run, so they are absorbed
	// instead of queueing a second pass.
	debouncing bool
	pending    bool
	// failures counts consecutive failed attempts of the current pass and is
	// reset as soon as one succeeds.
	failures int
}

func newValidationScheduler(debounce, timeout time.Duration, run func(context.Context, uuid.UUID) error, onError func(error)) *validationScheduler {
	return &validationScheduler{
		runs:       map[uuid.UUID]*scheduledRun{},
		debounce:   debounce,
		timeout:    timeout,
		retryBase:  revalidateRetryBase,
		retryMax:   revalidateRetryMax,
		maxRetries: revalidateMaxRetries,
		run:        run,
		onError:    onError,
		pause:      time.Sleep,
	}
}

// ScheduleRevalidate queues a background revalidation of one project. Saves
// call it instead of running the validator inline.
func (s *Service) ScheduleRevalidate(projectID uuid.UUID) {
	if s == nil || s.scheduler == nil {
		return
	}
	s.scheduler.schedule(projectID)
}

// schedule marks the project dirty and starts a worker only when none is
// running for it.
func (s *validationScheduler) schedule(projectID uuid.UUID) {
	if s == nil {
		return
	}
	s.mu.Lock()
	st := s.runs[projectID]
	if st == nil {
		st = &scheduledRun{}
		s.runs[projectID] = st
	}
	if st.running {
		if !st.debouncing {
			st.pending = true
		}
		s.mu.Unlock()
		return
	}
	st.running = true
	st.debouncing = s.debounce > 0
	s.wg.Add(1)
	s.mu.Unlock()
	go s.loop(projectID, st)
}

// loop debounces the first run, retries failures with bounded backoff, and keeps
// running while changes arrived during the previous pass.
func (s *validationScheduler) loop(projectID uuid.UUID, st *scheduledRun) {
	defer s.wg.Done()
	if s.debounce > 0 {
		s.sleep(s.debounce)
		s.mu.Lock()
		st.debouncing = false
		s.mu.Unlock()
	}
	for {
		err := s.runOnce(projectID)
		if err != nil {
			if s.onError != nil {
				s.onError(err)
			}
			s.mu.Lock()
			attempt := st.failures + 1
			retry := attempt <= s.maxRetries
			if retry {
				st.failures = attempt
			} else {
				st.failures = 0
			}
			s.mu.Unlock()
			if retry {
				s.sleep(s.backoff(attempt))
				continue
			}
		} else {
			s.mu.Lock()
			st.failures = 0
			s.mu.Unlock()
		}
		s.mu.Lock()
		if !st.pending {
			st.running = false
			delete(s.runs, projectID)
			s.mu.Unlock()
			return
		}
		st.pending = false
		s.mu.Unlock()
	}
}

func (s *validationScheduler) runOnce(projectID uuid.UUID) (err error) {
	if s.run == nil {
		return nil
	}
	// A panic in one validation must not take down the process nor leave the
	// project marked as running forever.
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("plot revalidation panic: %v\n%s", recovered, debug.Stack())
		}
	}()
	ctx := context.Background()
	cancel := func() {}
	if s.timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, s.timeout)
	}
	defer cancel()
	return s.run(ctx, projectID)
}

// backoff returns the delay before the given retry attempt (1-based).
func (s *validationScheduler) backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := s.retryBase
	for i := 1; i < attempt && delay > 0 && delay < s.retryMax; i++ {
		delay *= 2
	}
	if s.retryMax > 0 && delay > s.retryMax {
		delay = s.retryMax
	}
	return delay
}

func (s *validationScheduler) sleep(d time.Duration) {
	if d <= 0 {
		return
	}
	if s.pause != nil {
		s.pause(d)
		return
	}
	time.Sleep(d)
}

// wait blocks until every scheduled worker exits; used by tests.
func (s *validationScheduler) wait() {
	s.wg.Wait()
}
