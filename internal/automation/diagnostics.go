package automation

import (
	"context"
	"log/slog"
	"time"
)

// Diagnostics reports current state and process counters, never targets or credentials.
func (s *Service) Diagnostics(ctx context.Context) (map[string]any, error) {
	return s.diagnosticsAt(ctx, time.Now())
}
func (s *Service) observeExecution(elapsed time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.executionAttempts++
	ms := float64(elapsed.Microseconds()) / 1000
	s.executionTotalMS += ms
	s.executionMaxMS = max(s.executionMaxMS, ms)
}
func (s *Service) observeStage(stage string, e error, at time.Time) {
	s.mu.Lock()
	observation := &s.workerObservation
	if stage == "scheduler" {
		observation = &s.schedulerObservation
	}
	budget := workerStaleAfter
	if stage == "scheduler" {
		budget = schedulerStaleAfter
	}
	updateStage(observation, e, at, s.startedAt, budget)
	if e != nil {
		s.lastRuntimeError = stamp(at)
		if stage == "worker" {
			s.workerErrors++
		} else {
			s.schedulerErrors++
		}
	}
	s.mu.Unlock()
	if e != nil {
		slog.Error("automation operation failed", "stage", stage, "code", "AUTOMATION_INTERNAL_ERROR")
	}
}

func updateStage(o *stageObservation, e error, at, started time.Time, budget time.Duration) {
	previous := o.LastSuccess
	if previous.IsZero() {
		previous = started
	}
	o.LastAttempt = at
	if e == nil {
		if !o.FailureSince.IsZero() || at.Sub(previous) > budget {
			o.Recovered = at
		}
		o.LastSuccess = at
		o.FailureSince = time.Time{}
	} else {
		if o.FailureSince.IsZero() {
			o.FailureSince = at
		}
		o.LastError = at
	}
}
func (s *Service) observeWorker(slot int, e error, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := &s.workerObservations[slot]
	before := o.Recovered
	updateStage(o, e, at, s.startedAt, workerStaleAfter)
	if o.Recovered.After(before) {
		s.workerObservation.Recovered = o.Recovered
	}
}
