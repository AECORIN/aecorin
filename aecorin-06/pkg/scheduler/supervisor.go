package scheduler

import (
	"context"
	"errors"
)

// Supervisor is the top-level coordinator: it accepts a goal and delegates
// planning, execution and result aggregation to Scheduler.
type Supervisor struct {
	scheduler *Scheduler
}

func NewSupervisor(scheduler *Scheduler) (*Supervisor, error) {
	if scheduler == nil {
		return nil, errors.New("scheduler is required")
	}
	return &Supervisor{scheduler: scheduler}, nil
}

func (s *Supervisor) Run(ctx context.Context, request Request) (Report, error) {
	return s.scheduler.Run(ctx, request)
}
