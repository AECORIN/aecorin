package gateway

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/aecorin/aecorin/pkg/llm"
)

var ErrProviderNotFound = errors.New("gateway provider not found")
var ErrModelNotFound = errors.New("gateway model not found")

// ProviderRegistry stores provider adapters by a stable, lowercase name.
type ProviderRegistry struct {
	mu        sync.RWMutex
	providers map[string]llm.Model
}

func NewProviderRegistry() *ProviderRegistry {
	return &ProviderRegistry{providers: make(map[string]llm.Model)}
}

func (r *ProviderRegistry) Register(name string, provider llm.Model) error {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return errors.New("provider name is required")
	}
	if provider == nil {
		return errors.New("provider cannot be nil")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.providers[name]; exists {
		return fmt.Errorf("provider %q is already registered", name)
	}
	r.providers[name] = provider
	return nil
}

func (r *ProviderRegistry) Get(name string) (llm.Model, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	r.mu.RLock()
	provider, ok := r.providers[name]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrProviderNotFound, name)
	}
	return provider, nil
}

// ModelRoute maps a public model alias to a provider and its upstream model ID.
type ModelRoute struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

type ModelRegistry struct {
	mu     sync.RWMutex
	routes map[string]ModelRoute
}

func NewModelRegistry() *ModelRegistry {
	return &ModelRegistry{routes: make(map[string]ModelRoute)}
}

func (r *ModelRegistry) Register(alias string, route ModelRoute) error {
	alias = strings.TrimSpace(alias)
	route.Provider = strings.ToLower(strings.TrimSpace(route.Provider))
	route.Model = strings.TrimSpace(route.Model)
	if alias == "" || route.Provider == "" || route.Model == "" {
		return errors.New("model alias, provider and upstream model are required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.routes[alias]; exists {
		return fmt.Errorf("model alias %q is already registered", alias)
	}
	r.routes[alias] = route
	return nil
}

func (r *ModelRegistry) Resolve(alias string) (ModelRoute, error) {
	r.mu.RLock()
	route, ok := r.routes[strings.TrimSpace(alias)]
	r.mu.RUnlock()
	if !ok {
		return ModelRoute{}, fmt.Errorf("%w: %s", ErrModelNotFound, alias)
	}
	return route, nil
}

func (r *ModelRegistry) Aliases() []string {
	r.mu.RLock()
	aliases := make([]string, 0, len(r.routes))
	for alias := range r.routes {
		aliases = append(aliases, alias)
	}
	r.mu.RUnlock()
	sort.Strings(aliases)
	return aliases
}
