package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// PlannerFunc adapts a function to the Planner interface.
type PlannerFunc func(context.Context, Request) ([]Subtask, error)

func (f PlannerFunc) Plan(ctx context.Context, request Request) ([]Subtask, error) {
	return f(ctx, request)
}

// StaticPlanner is useful for deterministic workflows and tests. A model-backed
// Planner can implement the same interface in a later increment.
type StaticPlanner struct {
	Steps []Subtask
}

func (p StaticPlanner) Plan(ctx context.Context, request Request) ([]Subtask, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(request.Goal) == "" {
		return nil, errors.New("request goal is required")
	}
	if len(p.Steps) == 0 {
		return nil, ErrNoSubtasks
	}
	steps := make([]Subtask, len(p.Steps))
	for i, step := range p.Steps {
		step.ParentID = request.ID
		if step.ID == "" {
			step.ID = fmt.Sprintf("%s-%02d", request.ID, i+1)
		}
		if step.Input == "" {
			step.Input = step.Description
		}
		steps[i] = step
	}
	return steps, nil
}
