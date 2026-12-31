package scheduler

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNoWorkers       = errors.New("no workers registered")
	ErrNoSubtasks      = errors.New("planner returned no subtasks")
	ErrDuplicateWorker = errors.New("worker already registered")
	ErrWorkerNotFound  = errors.New("worker not found")
)

type Request struct {
	ID    string `json:"id"`
	Goal  string `json:"goal"`
	Input string `json:"input,omitempty"`
}

type Subtask struct {
	ID          string `json:"id"`
	ParentID    string `json:"parent_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Worker      string `json:"worker,omitempty"`
	Input       string `json:"input,omitempty"`
}

type Result struct {
	SubtaskID string        `json:"subtask_id"`
	Worker    string        `json:"worker"`
	Output    string        `json:"output,omitempty"`
	Error     string        `json:"error,omitempty"`
	StartedAt time.Time     `json:"started_at"`
	EndedAt   time.Time     `json:"ended_at"`
	Duration  time.Duration `json:"duration"`
}

type Report struct {
	RequestID string    `json:"request_id"`
	Goal      string    `json:"goal"`
	Results   []Result  `json:"results"`
	Summary   string    `json:"summary"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
}

type Planner interface {
	Plan(context.Context, Request) ([]Subtask, error)
}

type Worker interface {
	Name() string
	Execute(context.Context, Subtask) (string, error)
}

type Aggregator interface {
	Aggregate(context.Context, Request, []Result) (string, error)
}

type Options struct {
	MaxConcurrency int
}
