package tools

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/aecorin/aecorin/pkg/llm"
)

type Handler func(ctx context.Context, arguments map[string]any) (any, error)

type Tool struct {
	Spec    llm.ToolDefinition
	Handler Handler
}

type Registry struct {
	mu    sync.RWMutex
	tools map[string]Tool
}

func NewRegistry() *Registry { return &Registry{tools: make(map[string]Tool)} }
func (r *Registry) Register(tool Tool) error {
	name := strings.TrimSpace(tool.Spec.Name)
	if name == "" {
		return errors.New("tool name is required")
	}
	if tool.Handler == nil {
		return fmt.Errorf("tool %q handler is required", name)
	}
	if len(tool.Spec.Parameters) == 0 {
		return fmt.Errorf("tool %q JSON schema is required", name)
	}
	if err := validateSchemaDocument(tool.Spec.Parameters); err != nil {
		return fmt.Errorf("tool %q schema: %w", name, err)
	}
	tool.Spec.Name = name
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[name]; exists {
		return fmt.Errorf("tool %q is already registered", name)
	}
	r.tools[name] = tool
	return nil
}
func (r *Registry) Get(name string) (Tool, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	if !ok {
		return Tool{}, fmt.Errorf("tool %q not found", name)
	}
	return t, nil
}
func (r *Registry) List() []llm.ToolDefinition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.tools))
	for n := range r.tools {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]llm.ToolDefinition, 0, len(names))
	for _, n := range names {
		out = append(out, r.tools[n].Spec)
	}
	return out
}
