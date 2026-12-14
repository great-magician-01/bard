package ai

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/great-magician-01/bard/internal/entity"
)

// runMeter accumulates one execution's token usage across every provider call
// it makes (including failed and degraded attempts) and writes exactly one
// ledger row for that execution, whether it succeeds or fails. A later retry
// gets a new meter because its provider calls also consume new tokens.
type runMeter struct {
	svc         *Service
	purpose     string
	requestedBy *uuid.UUID
	jobID       *uuid.UUID
	projectID   *uuid.UUID
	profile     *entity.ModelProfile
	usage       Usage
	done        bool
}

// newRunMeter meters one execution of a background job.
func (s *Service) newRunMeter(job entity.AIJob, purpose string) *runMeter {
	jobID := job.ID
	return &runMeter{svc: s, purpose: purpose, requestedBy: job.RequestedBy, jobID: &jobID}
}

// newCallMeter meters one interactive call that has no job row.
func (s *Service) newCallMeter(userID *uuid.UUID, purpose string) *runMeter {
	return &runMeter{svc: s, purpose: purpose, requestedBy: userID}
}

func (m *runMeter) setProject(id uuid.UUID) {
	if m == nil {
		return
	}
	pid := id
	m.projectID = &pid
}

func (m *runMeter) setProfile(p *entity.ModelProfile) {
	if m == nil {
		return
	}
	m.profile = p
}

func (m *runMeter) add(u Usage) {
	if m == nil {
		return
	}
	m.usage.Add(u)
}

func (m *runMeter) totals() (int, int) {
	if m == nil {
		return 0, 0
	}
	return m.usage.TokensIn, m.usage.TokensOut
}

// flush records the accumulated usage once. It uses a fresh context so a
// canceled job or a closing server never drops metering data.
func (m *runMeter) flush() {
	if m == nil || m.done || m.svc == nil {
		return
	}
	m.done = true
	if m.profile == nil || m.usage.Empty() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m.svc.recordUsage(ctx, m.requestedBy, m.projectID, m.purpose, m.profile, m.usage, m.jobID)
}

// completeJSON runs one structured completion under the configured per-call
// timeout and returns the token usage of every attempt, including the failure
// path, so callers can meter degraded and failed structured calls.
func (s *Service) completeJSON(ctx context.Context, profile *entity.ModelProfile, apiKey string, req ChatRequest, schemaName string) (string, Usage, error) {
	callCtx, cancel := s.chatContext(ctx)
	defer cancel()
	res, obj, err := CompleteJSON(callCtx, s.provider, req, profile.Capabilities, schemaName)
	var usage Usage
	if res != nil {
		usage = res.Usage
	}
	if err != nil {
		return "", usage, err
	}
	return obj, usage, nil
}
