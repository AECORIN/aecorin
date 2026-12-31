package router

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aecorin/aecorin/pkg/llm"
)

type fakeModel struct {
	generate func(context.Context, llm.Request) (llm.Response, error)
	stream   func(context.Context, llm.Request, func(llm.Chunk) error) error
}

func (f fakeModel) Generate(ctx context.Context, req llm.Request) (llm.Response, error) {
	return f.generate(ctx, req)
}
func (f fakeModel) Stream(ctx context.Context, req llm.Request, onChunk func(llm.Chunk) error) error {
	return f.stream(ctx, req, onChunk)
}

func TestSelectUsesCapabilityAndCostPolicy(t *testing.T) {
	r, err := New(Config{DefaultStrategy: StrategyCost})
	if err != nil {
		t.Fatal(err)
	}
	stub := fakeModel{
		generate: func(context.Context, llm.Request) (llm.Response, error) { return llm.Response{}, nil },
		stream:   func(context.Context, llm.Request, func(llm.Chunk) error) error { return nil },
	}
	for _, model := range []Model{
		{Name: "cheap-text", ProviderName: "p1", UpstreamModel: "m1", Client: stub, Capabilities: []Capability{CapabilityText, CapabilityStreaming}, InputCostPer1M: 1, OutputCostPer1M: 2, Priority: 1},
		{Name: "premium-code", ProviderName: "p2", UpstreamModel: "m2", Client: stub, Capabilities: []Capability{CapabilityText, CapabilityStreaming, CapabilityCode}, InputCostPer1M: 8, OutputCostPer1M: 10, Priority: 2},
	} {
		if err := r.Register(model); err != nil {
			t.Fatal(err)
		}
	}
	selected, err := r.Select(Requirements{Task: "code", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	if selected.Name != "premium-code" {
		t.Fatalf("selected %q, want premium-code", selected.Name)
	}
}

func TestGenerateFallsBackWhenFirstProviderFails(t *testing.T) {
	r, _ := New(Config{DefaultStrategy: StrategyPriority, FailureThreshold: 1, Cooldown: time.Minute})
	first := fakeModel{
		generate: func(context.Context, llm.Request) (llm.Response, error) {
			return llm.Response{}, errors.New("provider down")
		},
		stream: func(context.Context, llm.Request, func(llm.Chunk) error) error { return errors.New("provider down") },
	}
	second := fakeModel{
		generate: func(_ context.Context, req llm.Request) (llm.Response, error) {
			if req.Model != "healthy-upstream" {
				t.Errorf("model = %q", req.Model)
			}
			return llm.Response{Content: "fallback worked"}, nil
		},
		stream: func(_ context.Context, _ llm.Request, onChunk func(llm.Chunk) error) error {
			return onChunk(llm.Chunk{Text: "fallback stream"})
		},
	}
	if err := r.Register(Model{Name: "primary", ProviderName: "p1", UpstreamModel: "bad-upstream", Client: first, Capabilities: []Capability{CapabilityText}, Priority: 1}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(Model{Name: "fallback", ProviderName: "p2", UpstreamModel: "healthy-upstream", Client: second, Capabilities: []Capability{CapabilityText}, Priority: 2}); err != nil {
		t.Fatal(err)
	}
	response, selected, err := r.Generate(context.Background(), llm.Request{Messages: []llm.Message{{Role: "user", Content: "hello"}}}, Requirements{Task: "general"})
	if err != nil {
		t.Fatal(err)
	}
	if selected.Name != "fallback" || response.Content != "fallback worked" {
		t.Fatalf("selection=%+v response=%+v", selected, response)
	}
	status := r.Status()
	if status[0].Name != "fallback" || !status[0].Healthy {
		t.Fatalf("unexpected statuses: %+v", status)
	}
}

func TestLatencyStrategyUsesObservedLatency(t *testing.T) {
	r, _ := New(Config{DefaultStrategy: StrategyLatency})
	stub := fakeModel{
		generate: func(context.Context, llm.Request) (llm.Response, error) { return llm.Response{}, nil },
		stream:   func(context.Context, llm.Request, func(llm.Chunk) error) error { return nil },
	}
	for _, name := range []string{"slow", "fast"} {
		if err := r.Register(Model{Name: name, ProviderName: name, UpstreamModel: name, Client: stub, Capabilities: []Capability{CapabilityText}}); err != nil {
			t.Fatal(err)
		}
	}
	r.Record("slow", 900*time.Millisecond, nil)
	r.Record("fast", 100*time.Millisecond, nil)
	selected, err := r.Select(Requirements{Task: "general"})
	if err != nil {
		t.Fatal(err)
	}
	if selected.Name != "fast" {
		t.Fatalf("selected %q, want fast", selected.Name)
	}
}

func TestStreamDoesNotRetryAfterVisibleChunk(t *testing.T) {
	r, _ := New(Config{DefaultStrategy: StrategyPriority})
	calls := 0
	provider := fakeModel{
		generate: func(context.Context, llm.Request) (llm.Response, error) { return llm.Response{}, nil },
		stream: func(_ context.Context, _ llm.Request, onChunk func(llm.Chunk) error) error {
			calls++
			if err := onChunk(llm.Chunk{Text: "partial"}); err != nil {
				return err
			}
			return errors.New("connection dropped")
		},
	}
	for _, name := range []string{"a", "b"} {
		if err := r.Register(Model{Name: name, ProviderName: name, UpstreamModel: name, Client: provider, Capabilities: []Capability{CapabilityText, CapabilityStreaming}}); err != nil {
			t.Fatal(err)
		}
	}
	var output strings.Builder
	_, err := r.Stream(context.Background(), llm.Request{}, Requirements{Task: "general", Streaming: true}, func(chunk llm.Chunk) error { output.WriteString(chunk.Text); return nil })
	if err == nil || calls != 1 || output.String() != "partial" {
		t.Fatalf("err=%v calls=%d output=%q", err, calls, output.String())
	}
}

func TestCheckHealthUpdatesStatus(t *testing.T) {
	r, _ := New(Config{FailureThreshold: 1, Cooldown: time.Minute})
	stub := fakeModel{
		generate: func(context.Context, llm.Request) (llm.Response, error) {
			return llm.Response{}, errors.New("unreachable")
		},
		stream: func(context.Context, llm.Request, func(llm.Chunk) error) error { return nil },
	}
	if err := r.Register(Model{Name: "offline", ProviderName: "p", UpstreamModel: "m", Client: stub, Capabilities: []Capability{CapabilityText}}); err != nil {
		t.Fatal(err)
	}
	if err := r.CheckHealth(context.Background(), "offline"); err == nil {
		t.Fatal("expected probe failure")
	}
	status := r.Status()
	if len(status) != 1 || status[0].Healthy || !strings.Contains(status[0].LastError, "unreachable") {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestCostStrategySelectsCheapestEligibleModel(t *testing.T) {
	r, err := New(Config{DefaultStrategy: StrategyCost})
	if err != nil {
		t.Fatal(err)
	}
	stub := fakeModel{
		generate: func(context.Context, llm.Request) (llm.Response, error) { return llm.Response{}, nil },
		stream:   func(context.Context, llm.Request, func(llm.Chunk) error) error { return nil },
	}
	for _, model := range []Model{
		{Name: "expensive", ProviderName: "p1", UpstreamModel: "m1", Client: stub, Capabilities: []Capability{CapabilityText}, InputCostPer1M: 8, OutputCostPer1M: 20},
		{Name: "economical", ProviderName: "p2", UpstreamModel: "m2", Client: stub, Capabilities: []Capability{CapabilityText}, InputCostPer1M: 1, OutputCostPer1M: 2},
	} {
		if err := r.Register(model); err != nil {
			t.Fatal(err)
		}
	}
	selected, err := r.Select(Requirements{Task: "general"})
	if err != nil {
		t.Fatal(err)
	}
	if selected.Name != "economical" {
		t.Fatalf("selected %q, want economical", selected.Name)
	}
}

func TestRuleCanExcludeProviderAndDisableModel(t *testing.T) {
	r, err := New(Config{DefaultStrategy: StrategyPriority, Rules: []Rule{{Task: "general", ExcludedProviders: []string{"blocked"}}}})
	if err != nil {
		t.Fatal(err)
	}
	stub := fakeModel{
		generate: func(context.Context, llm.Request) (llm.Response, error) { return llm.Response{}, nil },
		stream:   func(context.Context, llm.Request, func(llm.Chunk) error) error { return nil },
	}
	if err := r.Register(Model{Name: "blocked-model", ProviderName: "blocked", UpstreamModel: "m1", Client: stub, Capabilities: []Capability{CapabilityText}, Priority: 1}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(Model{Name: "allowed-model", ProviderName: "allowed", UpstreamModel: "m2", Client: stub, Capabilities: []Capability{CapabilityText}, Priority: 2}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled("allowed-model", false); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Select(Requirements{Task: "general"}); err != ErrNoCandidate {
		t.Fatalf("error = %v, want ErrNoHealthyModel", err)
	}
}

func TestUnhealthyModelIsSkippedDuringCooldown(t *testing.T) {
	r, err := New(Config{DefaultStrategy: StrategyPriority, FailureThreshold: 1, Cooldown: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	stub := fakeModel{
		generate: func(context.Context, llm.Request) (llm.Response, error) {
			return llm.Response{}, errors.New("upstream unavailable")
		},
		stream: func(context.Context, llm.Request, func(llm.Chunk) error) error {
			return errors.New("upstream unavailable")
		},
	}
	if err := r.Register(Model{Name: "only", ProviderName: "p", UpstreamModel: "m", Client: stub, Capabilities: []Capability{CapabilityText}}); err != nil {
		t.Fatal(err)
	}
	_, _, firstErr := r.Generate(context.Background(), llm.Request{Messages: []llm.Message{{Role: "user", Content: "hi"}}}, Requirements{Task: "general"})
	if firstErr == nil {
		t.Fatal("expected first provider error")
	}
	_, err = r.Select(Requirements{Task: "general"})
	if !errors.Is(err, ErrNoHealthyModel) {
		t.Fatalf("error = %v, want ErrNoHealthyModel", err)
	}
}
