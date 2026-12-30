package llm

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var ErrProviderNotFound = errors.New("provider not found")

// Registry stores named Model implementations and is safe for concurrent use.
type Registry struct {
	mu     sync.RWMutex
	models map[string]Model
}

func NewRegistry() *Registry {
	return &Registry{models: make(map[string]Model)}
}

func (r *Registry) Register(name string, model Model) error {
	name = strings.TrimSpace(strings.ToLower(name))
	if name == "" {
		return errors.New("provider name is required")
	}
	if model == nil {
		return errors.New("model provider cannot be nil")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.models[name]; exists {
		return fmt.Errorf("provider %q is already registered", name)
	}
	r.models[name] = model
	return nil
}

func (r *Registry) Get(name string) (Model, error) {
	name = strings.TrimSpace(strings.ToLower(name))
	r.mu.RLock()
	model, ok := r.models[name]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrProviderNotFound, name)
	}
	return model, nil
}

func (r *Registry) Names() []string {
	r.mu.RLock()
	names := make([]string, 0, len(r.models))
	for name := range r.models {
		names = append(names, name)
	}
	r.mu.RUnlock()
	sort.Strings(names)
	return names
}
