package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

type Runtime struct {
	registry *Registry
	store    TaskStore
	workers  int
	mu       sync.Mutex
	started  bool
	stopping bool
	root     context.Context
	cancel   context.CancelFunc
	queue    chan string
	active   map[string]context.CancelFunc
	wg       sync.WaitGroup
}

func New(registry *Registry, store TaskStore, options Options) (*Runtime, error) {
	if registry == nil {
		return nil, errors.New("agent registry is required")
	}
	if store == nil {
		return nil, errors.New("task store is required")
	}
	if options.Workers <= 0 {
		options.Workers = 2
	}
	return &Runtime{registry: registry, store: store, workers: options.Workers, active: make(map[string]context.CancelFunc)}, nil
}

// Start launches workers and re-queues unfinished tasks left by a previous process.
func (r *Runtime) Start(parent context.Context) error {
	if parent == nil {
		parent = context.Background()
	}
	r.mu.Lock()
	if r.started {
		r.mu.Unlock()
		return errors.New("runtime already started")
	}
	root, cancel := context.WithCancel(parent)
	r.root, r.cancel, r.started, r.stopping = root, cancel, true, false
	r.queue = make(chan string, 1024)
	r.mu.Unlock()

	tasks, err := r.store.List(root)
	if err != nil {
		cancel()
		r.mu.Lock()
		r.started = false
		r.mu.Unlock()
		return fmt.Errorf("load tasks for recovery: %w", err)
	}
	r.mu.Lock()
	r.queue = make(chan string, len(tasks)+1)
	queue := r.queue
	r.mu.Unlock()
	for _, task := range tasks {
		if task.State == StateRunning || task.State == StateQueued {
			if task.State == StateRunning {
				task.State = StateQueued
				task.UpdatedAt = time.Now().UTC()
				task.Error = ""
				if err := r.store.Update(root, task); err != nil {
					cancel()
					r.mu.Lock()
					r.started = false
					r.mu.Unlock()
					return fmt.Errorf("recover task %s: %w", task.ID, err)
				}
			}
			select {
			case queue <- task.ID:
			case <-root.Done():
				cancel()
				r.mu.Lock()
				r.started = false
				r.mu.Unlock()
				return root.Err()
			}
		}
	}
	for i := 0; i < r.workers; i++ {
		r.wg.Add(1)
		go r.worker(root)
	}
	return nil
}

func (r *Runtime) Submit(ctx context.Context, agentName, input string) (Task, error) {
	if strings.TrimSpace(input) == "" {
		return Task{}, errors.New("task input is required")
	}
	if _, err := r.registry.Get(agentName); err != nil {
		return Task{}, err
	}
	r.mu.Lock()
	if !r.started || r.stopping {
		r.mu.Unlock()
		return Task{}, ErrNotRunning
	}
	root, queue := r.root, r.queue
	r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Task{}, err
	}
	id, err := newID()
	if err != nil {
		return Task{}, err
	}
	now := time.Now().UTC()
	task := Task{ID: id, AgentName: agentName, Input: input, State: StateQueued, CreatedAt: now, UpdatedAt: now}
	if err := r.store.Create(ctx, task); err != nil {
		return Task{}, fmt.Errorf("persist task: %w", err)
	}
	select {
	case queue <- id:
		return task, nil
	case <-ctx.Done():
		task.State = StateCanceled
		task.Error = ctx.Err().Error()
		task.EndedAt = time.Now().UTC()
		task.UpdatedAt = task.EndedAt
		_ = r.store.Update(context.Background(), task)
		return task, ctx.Err()
	case <-root.Done():
		return task, root.Err()
	}
}

func (r *Runtime) Cancel(ctx context.Context, id string) error {
	r.mu.Lock()
	task, err := r.store.Get(ctx, id)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	if task.State.Terminal() {
		r.mu.Unlock()
		return fmt.Errorf("%w: task is already %s", ErrInvalidTransition, task.State)
	}
	if cancel := r.active[id]; cancel != nil {
		cancel()
		r.mu.Unlock()
		return nil
	}
	task.State, task.Error = StateCanceled, context.Canceled.Error()
	task.EndedAt = time.Now().UTC()
	task.UpdatedAt = task.EndedAt
	err = r.store.Update(ctx, task)
	r.mu.Unlock()
	return err
}

func (r *Runtime) Get(ctx context.Context, id string) (Task, error) { return r.store.Get(ctx, id) }
func (r *Runtime) List(ctx context.Context) ([]Task, error)         { return r.store.List(ctx) }

func (r *Runtime) Stop(ctx context.Context) error {
	r.mu.Lock()
	if !r.started {
		r.mu.Unlock()
		return nil
	}
	r.stopping = true
	cancel := r.cancel
	r.mu.Unlock()
	cancel()
	done := make(chan struct{})
	go func() { r.wg.Wait(); close(done) }()
	select {
	case <-done:
		r.mu.Lock()
		r.started = false
		r.stopping = false
		r.active = make(map[string]context.CancelFunc)
		r.mu.Unlock()
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Runtime) worker(root context.Context) {
	defer r.wg.Done()
	for {
		select {
		case <-root.Done():
			return
		case id := <-r.queue:
			if err := root.Err(); err != nil {
				return
			}
			r.execute(root, id)
		}
	}
}

func (r *Runtime) execute(root context.Context, id string) {
	task, err := r.store.Get(root, id)
	if err != nil || task.State.Terminal() {
		return
	}
	def, err := r.registry.Get(task.AgentName)
	if err != nil {
		task.State = StateFailed
		task.Error = err.Error()
		task.EndedAt = time.Now().UTC()
		task.UpdatedAt = task.EndedAt
		_ = r.store.Update(context.Background(), task)
		return
	}
	ctx, cancel := context.WithCancel(root)

	// Serialize the queued -> running transition with Cancel. This prevents a
	// cancellation racing with worker pickup from being overwritten by running.
	r.mu.Lock()
	task, err = r.store.Get(root, id)
	if err != nil || task.State.Terminal() {
		r.mu.Unlock()
		cancel()
		return
	}
	r.active[id] = cancel
	task.State, task.Attempts = StateRunning, task.Attempts+1
	task.StartedAt = time.Now().UTC()
	task.UpdatedAt = task.StartedAt
	err = r.store.Update(ctx, task)
	r.mu.Unlock()
	if err != nil {
		cancel()
		r.mu.Lock()
		delete(r.active, id)
		r.mu.Unlock()
		return
	}
	defer func() {
		cancel()
		r.mu.Lock()
		delete(r.active, id)
		r.mu.Unlock()
	}()

	output, runErr := def.Handler(ctx, task.Input)
	ended := time.Now().UTC()
	task.UpdatedAt, task.EndedAt = ended, ended
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		task.State = StateCanceled
		if runErr != nil {
			task.Error = runErr.Error()
		} else {
			task.Error = ctx.Err().Error()
		}
	} else if runErr != nil {
		task.State, task.Error = StateFailed, runErr.Error()
	} else {
		task.State, task.Output, task.Error = StateSucceeded, output, ""
	}
	_ = r.store.Update(context.Background(), task)
}

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
