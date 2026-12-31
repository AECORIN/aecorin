package scheduler

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

type WorkerRegistry struct {
	mu      sync.RWMutex
	workers map[string]Worker
}

func NewWorkerRegistry() *WorkerRegistry {
	return &WorkerRegistry{workers: make(map[string]Worker)}
}

func (r *WorkerRegistry) Register(worker Worker) error {
	if worker == nil || strings.TrimSpace(worker.Name()) == "" {
		return fmt.Errorf("worker and worker name are required")
	}
	name := strings.TrimSpace(worker.Name())
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.workers[name]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateWorker, name)
	}
	r.workers[name] = worker
	return nil
}

func (r *WorkerRegistry) Get(name string) (Worker, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	worker, ok := r.workers[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrWorkerNotFound, name)
	}
	return worker, nil
}

func (r *WorkerRegistry) List() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.workers))
	for name := range r.workers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
