package ai

import (
	"context"
	"fmt"
	"sync"

	"github.com/great-magician-01/bard/internal/entity"
)

// semaphore is a counting semaphore whose acquire honors the caller context,
// so a canceled job or a shutdown never blocks forever waiting for a model slot.
type semaphore struct {
	tokens chan struct{}
}

func newSemaphore(size int) *semaphore {
	if size < 1 {
		size = 1
	}
	return &semaphore{tokens: make(chan struct{}, size)}
}

func (s *semaphore) acquire(ctx context.Context) error {
	select {
	case s.tokens <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *semaphore) release() {
	select {
	case <-s.tokens:
	default:
	}
}

func (s *semaphore) size() int { return cap(s.tokens) }

// profileSemaphore returns the shared concurrency limiter of one profile. The
// key includes the configured concurrency so reconfiguring a profile takes
// effect for new calls without stranding in-flight holders on an old channel.
func (s *Service) profileSemaphore(profile *entity.ModelProfile) *semaphore {
	size := profile.Capabilities.Concurrency
	if size <= 0 {
		size = 1
	}
	key := fmt.Sprintf("%s|%d", profile.ID, size)
	s.semMu.Lock()
	defer s.semMu.Unlock()
	if s.sems == nil {
		s.sems = map[string]*semaphore{}
	}
	if sem, ok := s.sems[key]; ok {
		return sem
	}
	sem := newSemaphore(size)
	s.sems[key] = sem
	return sem
}

// resolveProfileSlot resolves the profile for a purpose and waits for one of
// its configured concurrency slots. The returned release func must always be
// called (it is a no-op when resolution failed).
func (s *Service) resolveProfileSlot(ctx context.Context, purpose string) (*entity.ModelProfile, string, func(), error) {
	profile, apiKey, err := s.resolveProfile(ctx, purpose)
	if err != nil {
		return nil, "", func() {}, err
	}
	sem := s.profileSemaphore(profile)
	if err := sem.acquire(ctx); err != nil {
		return nil, "", func() {}, err
	}
	var once sync.Once
	return profile, apiKey, func() { once.Do(sem.release) }, nil
}
