package router

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aecorin/aecorin/pkg/llm"
)

type modelStats struct {
	failures      int
	avgLatency    time.Duration
	lastError     string
	cooldownUntil time.Time
	observations  uint64
}

type Router struct {
	mu     sync.RWMutex
	models map[string]Model
	stats  map[string]*modelStats
	config Config
}

func New(config Config) (*Router, error) {
	if config.DefaultStrategy == "" {
		config.DefaultStrategy = StrategyPriority
	}
	if !validStrategy(config.DefaultStrategy) {
		return nil, ErrUnknownStrategy
	}
	if config.FailureThreshold <= 0 {
		config.FailureThreshold = 2
	}
	if config.Cooldown <= 0 {
		config.Cooldown = 30 * time.Second
	}
	if config.EWMAAlpha <= 0 || config.EWMAAlpha > 1 {
		config.EWMAAlpha = 0.25
	}
	for _, rule := range config.Rules {
		if rule.Strategy != "" && !validStrategy(rule.Strategy) {
			return nil, fmt.Errorf("rule for task %q: %w", rule.Task, ErrUnknownStrategy)
		}
	}
	return &Router{models: make(map[string]Model), stats: make(map[string]*modelStats), config: config}, nil
}

func (r *Router) Register(model Model) error {
	model.Name = strings.TrimSpace(model.Name)
	model.ProviderName = strings.TrimSpace(model.ProviderName)
	model.UpstreamModel = strings.TrimSpace(model.UpstreamModel)
	if model.Name == "" || model.ProviderName == "" || model.UpstreamModel == "" || model.Client == nil {
		return fmt.Errorf("model name, provider, upstream model and client are required")
	}
	if model.InputCostPer1M < 0 || model.OutputCostPer1M < 0 {
		return fmt.Errorf("model costs cannot be negative")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.models[model.Name]; exists {
		return fmt.Errorf("model %q is already registered", model.Name)
	}
	model.Capabilities = uniqueCapabilities(model.Capabilities)
	r.models[model.Name] = model
	r.stats[model.Name] = &modelStats{}
	return nil
}

func (r *Router) SetEnabled(name string, enabled bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	model, ok := r.models[name]
	if !ok {
		return fmt.Errorf("model %q is not registered", name)
	}
	model.Disabled = !enabled
	r.models[name] = model
	return nil
}

func (r *Router) Status() []ModelStatus {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]ModelStatus, 0, len(r.models))
	now := time.Now()
	for name := range r.models {
		st := r.stats[name]
		result = append(result, ModelStatus{
			Name: name, Healthy: st.cooldownUntil.IsZero() || !now.Before(st.cooldownUntil),
			Failures: st.failures, AverageLatency: st.avgLatency, LastError: st.lastError,
			CooldownUntil: st.cooldownUntil,
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

// Select returns the highest-ranked healthy model without making a provider call.
func (r *Router) Select(requirements Requirements) (Selection, error) {
	candidates, strategy, err := r.candidates(requirements)
	if err != nil {
		return Selection{}, err
	}
	if len(candidates) == 0 {
		return Selection{}, ErrNoHealthyModel
	}
	return selectionOf(candidates[0].model, strategy), nil
}

// Generate tries eligible models in policy order. A failed provider is marked
// unhealthy after the configured threshold and the next candidate is attempted.
func (r *Router) Generate(ctx context.Context, req llm.Request, requirements Requirements) (llm.Response, Selection, error) {
	candidates, strategy, err := r.candidates(requirements)
	if err != nil {
		return llm.Response{}, Selection{}, err
	}
	if len(candidates) == 0 {
		return llm.Response{}, Selection{}, ErrNoHealthyModel
	}
	var lastErr error
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return llm.Response{}, Selection{}, err
		}
		started := time.Now()
		modelReq := req
		modelReq.Model = candidate.model.UpstreamModel
		response, callErr := candidate.model.Client.Generate(ctx, modelReq)
		r.Record(candidate.model.Name, time.Since(started), callErr)
		if callErr == nil {
			return response, selectionOf(candidate.model, strategy), nil
		}
		lastErr = callErr
	}
	if lastErr == nil {
		lastErr = ErrNoHealthyModel
	}
	return llm.Response{}, Selection{}, fmt.Errorf("all eligible models failed: %w", lastErr)
}

// Stream may fail over only before the first content chunk is delivered. Retrying
// after visible output could duplicate text in the caller's stream.
func (r *Router) Stream(ctx context.Context, req llm.Request, requirements Requirements, onChunk func(llm.Chunk) error) (Selection, error) {
	if onChunk == nil {
		return Selection{}, fmt.Errorf("stream callback is required")
	}
	candidates, strategy, err := r.candidates(requirements)
	if err != nil {
		return Selection{}, err
	}
	if len(candidates) == 0 {
		return Selection{}, ErrNoHealthyModel
	}
	var lastErr error
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return Selection{}, err
		}
		started := time.Now()
		emitted := false
		modelReq := req
		modelReq.Model = candidate.model.UpstreamModel
		callErr := candidate.model.Client.Stream(ctx, modelReq, func(chunk llm.Chunk) error {
			if chunk.Text != "" {
				emitted = true
			}
			return onChunk(chunk)
		})
		r.Record(candidate.model.Name, time.Since(started), callErr)
		if callErr == nil {
			return selectionOf(candidate.model, strategy), nil
		}
		lastErr = callErr
		if emitted || ctx.Err() != nil {
			return Selection{}, callErr
		}
	}
	if lastErr == nil {
		lastErr = ErrNoHealthyModel
	}
	return Selection{}, fmt.Errorf("all eligible model streams failed: %w", lastErr)
}

// Record updates health and latency statistics. It is also used by active probes.
func (r *Router) Record(name string, latency time.Duration, callErr error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.stats[name]
	if !ok {
		return
	}
	if latency < 0 {
		latency = 0
	}
	if st.observations == 0 {
		st.avgLatency = latency
	} else {
		alpha := r.config.EWMAAlpha
		st.avgLatency = time.Duration(alpha*float64(latency) + (1-alpha)*float64(st.avgLatency))
	}
	st.observations++
	if callErr == nil {
		st.failures = 0
		st.lastError = ""
		st.cooldownUntil = time.Time{}
		return
	}
	st.failures++
	st.lastError = callErr.Error()
	if st.failures >= r.config.FailureThreshold {
		st.cooldownUntil = time.Now().Add(r.config.Cooldown)
	}
}

// CheckHealth performs an explicit low-cost model request. Callers should
// schedule this deliberately because probes may consume provider tokens.
func (r *Router) CheckHealth(ctx context.Context, name string) error {
	r.mu.RLock()
	model, ok := r.models[name]
	r.mu.RUnlock()
	if !ok {
		return fmt.Errorf("model %q is not registered", name)
	}
	started := time.Now()
	_, err := model.Client.Generate(ctx, llm.Request{
		Model:     model.UpstreamModel,
		Messages:  []llm.Message{{Role: "user", Content: "Reply with OK."}},
		MaxTokens: 4,
	})
	r.Record(name, time.Since(started), err)
	return err
}

type candidate struct {
	model Model
	score float64
}

func (r *Router) candidates(requirements Requirements) ([]candidate, Strategy, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	strategy := requirements.Strategy
	required := append([]Capability(nil), requirements.Required...)
	switch strings.ToLower(strings.TrimSpace(requirements.Task)) {
	case "code", "coding", "programming":
		required = append(required, CapabilityCode)
	case "reasoning", "analysis":
		required = append(required, CapabilityReasoning)
	case "vision", "image":
		required = append(required, CapabilityVision)
	case "tools", "tool-calling":
		required = append(required, CapabilityTools)
	default:
		required = append(required, CapabilityText)
	}
	if requirements.Streaming {
		required = append(required, CapabilityStreaming)
	}
	var excluded []string
	var maxInput, maxOutput float64
	for _, rule := range r.config.Rules {
		if rule.Task != "" && !strings.EqualFold(rule.Task, requirements.Task) {
			continue
		}
		if rule.Strategy != "" {
			strategy = rule.Strategy
		}
		required = append(required, rule.RequiredCapabilities...)
		excluded = append(excluded, rule.ExcludedProviders...)
		if rule.MaxInputCostPer1M > 0 {
			maxInput = rule.MaxInputCostPer1M
		}
		if rule.MaxOutputCostPer1M > 0 {
			maxOutput = rule.MaxOutputCostPer1M
		}
		break
	}
	if strategy == "" {
		strategy = r.config.DefaultStrategy
	}
	if !validStrategy(strategy) {
		return nil, "", ErrUnknownStrategy
	}
	now := time.Now()
	items := make([]candidate, 0, len(r.models))
	eligibleCount := 0
	for name, model := range r.models {
		if model.Disabled || !hasCapabilities(model.Capabilities, required) || containsFold(excluded, model.ProviderName) {
			continue
		}
		if maxInput > 0 && model.InputCostPer1M > maxInput {
			continue
		}
		if maxOutput > 0 && model.OutputCostPer1M > maxOutput {
			continue
		}
		eligibleCount++
		st := r.stats[name]
		if !st.cooldownUntil.IsZero() && now.Before(st.cooldownUntil) {
			continue
		}
		items = append(items, candidate{model: model, score: scoreModel(model, st, strategy)})
	}
	if eligibleCount == 0 {
		return nil, strategy, ErrNoCandidate
	}
	if len(items) == 0 {
		return nil, strategy, ErrNoHealthyModel
	}
	sort.Slice(items, func(i, j int) bool {
		if math.Abs(items[i].score-items[j].score) < 0.000001 {
			if items[i].model.Priority != items[j].model.Priority {
				return items[i].model.Priority < items[j].model.Priority
			}
			return items[i].model.Name < items[j].model.Name
		}
		return items[i].score < items[j].score
	})
	return items, strategy, nil
}

func scoreModel(model Model, stats *modelStats, strategy Strategy) float64 {
	cost := model.InputCostPer1M + model.OutputCostPer1M
	latency := float64(stats.avgLatency.Milliseconds())
	if stats.observations == 0 {
		latency = 10000 // conservative 10-second prior until measurements exist
	}
	switch strategy {
	case StrategyCost:
		return cost
	case StrategyLatency:
		return latency
	case StrategyBalanced:
		// Cost is normalized against a $100 / 1M-token reference; latency
		// against a 10-second reference. The weights are intentionally explicit.
		return 0.5*(cost/100.0) + 0.5*(latency/10000.0)
	default:
		return float64(model.Priority)
	}
}

func selectionOf(model Model, strategy Strategy) Selection {
	return Selection{Name: model.Name, ProviderName: model.ProviderName, UpstreamModel: model.UpstreamModel, Strategy: strategy}
}

func validStrategy(strategy Strategy) bool {
	return strategy == StrategyPriority || strategy == StrategyCost || strategy == StrategyLatency || strategy == StrategyBalanced
}

func hasCapabilities(available, required []Capability) bool {
	set := make(map[Capability]struct{}, len(available))
	for _, capability := range available {
		set[capability] = struct{}{}
	}
	for _, capability := range required {
		if _, ok := set[capability]; !ok {
			return false
		}
	}
	return true
}

func uniqueCapabilities(values []Capability) []Capability {
	seen := make(map[Capability]struct{}, len(values))
	result := make([]Capability, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; !ok {
			seen[value] = struct{}{}
			result = append(result, value)
		}
	}
	return result
}

func containsFold(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(value, target) {
			return true
		}
	}
	return false
}
