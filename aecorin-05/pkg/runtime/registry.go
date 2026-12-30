package runtime

import (
	"errors"
	"fmt"
	"strings"
	"sync"
)

type Registry struct {
	mu          sync.RWMutex
	definitions map[string]Definition
}

func NewRegistry() *Registry { return &Registry{definitions: make(map[string]Definition)} }

func (r *Registry) Register(def Definition) error {
	def.Name = strings.TrimSpace(def.Name)
	if def.Name == "" {
		return errors.New("agent name is required")
	}
	if def.Handler == nil {
		return fmt.Errorf("agent %q handler is required", def.Name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.definitions[def.Name]; ok {
		return fmt.Errorf("agent %q already registered", def.Name)
	}
	r.definitions[def.Name] = def
	return nil
}

func (r *Registry) Get(name string) (Definition, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	def, ok := r.definitions[name]
	if !ok {
		return Definition{}, fmt.Errorf("%w: %s", ErrAgentNotFound, name)
	}
	return def, nil
}
