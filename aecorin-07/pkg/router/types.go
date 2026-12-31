package router

import (
	"errors"
	"time"

	"github.com/aecorin/aecorin/pkg/llm"
)

type Capability string

const (
	CapabilityText      Capability = "text"
	CapabilityStreaming Capability = "streaming"
	CapabilityTools     Capability = "tools"
	CapabilityVision    Capability = "vision"
	CapabilityReasoning Capability = "reasoning"
	CapabilityCode      Capability = "code"
)

type Strategy string

const (
	StrategyPriority Strategy = "priority"
	StrategyCost     Strategy = "cost"
	StrategyLatency  Strategy = "latency"
	StrategyBalanced Strategy = "balanced"
)

var (
	ErrNoCandidate     = errors.New("no model satisfies routing requirements")
	ErrNoHealthyModel  = errors.New("no healthy model is available")
	ErrUnknownStrategy = errors.New("unknown routing strategy")
)

// Model describes a routable provider model and its operational metadata.
type Model struct {
	Name            string
	ProviderName    string
	UpstreamModel   string
	Client          llm.Model
	Capabilities    []Capability
	InputCostPer1M  float64
	OutputCostPer1M float64
	Priority        int
	Disabled        bool
}

// Rule is evaluated in declaration order. The first matching rule overrides
// the default strategy and may narrow the eligible model set.
type Rule struct {
	Task                 string
	Strategy             Strategy
	RequiredCapabilities []Capability
	ExcludedProviders    []string
	MaxInputCostPer1M    float64
	MaxOutputCostPer1M   float64
}

type Config struct {
	DefaultStrategy  Strategy
	Rules            []Rule
	FailureThreshold int
	Cooldown         time.Duration
	EWMAAlpha        float64
}

type Requirements struct {
	Task      string
	Strategy  Strategy
	Required  []Capability
	Streaming bool
}

type Selection struct {
	Name          string
	ProviderName  string
	UpstreamModel string
	Strategy      Strategy
}

type ModelStatus struct {
	Name           string        `json:"name"`
	Healthy        bool          `json:"healthy"`
	Failures       int           `json:"failures"`
	AverageLatency time.Duration `json:"average_latency"`
	LastError      string        `json:"last_error,omitempty"`
	CooldownUntil  time.Time     `json:"cooldown_until,omitempty"`
}
