package runtime

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotRunning        = errors.New("runtime is not running")
	ErrTaskNotFound      = errors.New("task not found")
	ErrAgentNotFound     = errors.New("agent definition not found")
	ErrInvalidTransition = errors.New("invalid task state transition")
)

type TaskState string

const (
	StateQueued    TaskState = "queued"
	StateRunning   TaskState = "running"
	StateSucceeded TaskState = "succeeded"
	StateFailed    TaskState = "failed"
	StateCanceled  TaskState = "canceled"
)

func (s TaskState) Terminal() bool {
	return s == StateSucceeded || s == StateFailed || s == StateCanceled
}

type AgentHandler func(context.Context, string) (string, error)

type Definition struct {
	Name        string
	Description string
	Handler     AgentHandler
}

type Task struct {
	ID        string    `json:"id"`
	AgentName string    `json:"agent_name"`
	Input     string    `json:"input"`
	Output    string    `json:"output,omitempty"`
	Error     string    `json:"error,omitempty"`
	State     TaskState `json:"state"`
	Attempts  int       `json:"attempts"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	StartedAt time.Time `json:"started_at,omitempty"`
	EndedAt   time.Time `json:"ended_at,omitempty"`
}

type TaskStore interface {
	Create(context.Context, Task) error
	Update(context.Context, Task) error
	Get(context.Context, string) (Task, error)
	List(context.Context) ([]Task, error)
}

type Options struct {
	Workers int
}
