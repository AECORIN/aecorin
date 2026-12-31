package tools

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/aecorin/aecorin/pkg/llm"
	"testing"
	"time"
)

const schema = `{"type":"object","properties":{"city":{"type":"string","minLength":1}},"required":["city"],"additionalProperties":false}`

func TestRegistryAndExecutor(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(Tool{Spec: llm.ToolDefinition{Name: "weather", Description: "weather", Parameters: json.RawMessage(schema)}, Handler: func(context.Context, map[string]any) (any, error) {
		return map[string]string{"condition": "sunny"}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	e, _ := NewExecutor(r, time.Second)
	got := e.Execute(context.Background(), llm.ToolCall{ID: "c1", Name: "weather", Arguments: `{"city":"Shanghai"}`})
	if got.IsError || got.Output != `{"condition":"sunny"}` {
		t.Fatalf("unexpected result: %+v", got)
	}
}
func TestExecutorRejectsInvalidArguments(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(Tool{Spec: llm.ToolDefinition{Name: "weather", Parameters: json.RawMessage(schema)}, Handler: func(context.Context, map[string]any) (any, error) { t.Fatal("handler must not run"); return nil, nil }})
	e, _ := NewExecutor(r, time.Second)
	got := e.Execute(context.Background(), llm.ToolCall{ID: "c1", Name: "weather", Arguments: `{"city":12}`})
	if !got.IsError {
		t.Fatal("expected schema error")
	}
}
func TestExecutorReturnsHandlerErrorAndRecoversPanic(t *testing.T) {
	r := NewRegistry()
	_ = r.Register(Tool{Spec: llm.ToolDefinition{Name: "fail", Parameters: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)}, Handler: func(context.Context, map[string]any) (any, error) { return nil, errors.New("offline") }})
	_ = r.Register(Tool{Spec: llm.ToolDefinition{Name: "panic", Parameters: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)}, Handler: func(context.Context, map[string]any) (any, error) { panic("boom") }})
	e, _ := NewExecutor(r, time.Second)
	for _, name := range []string{"fail", "panic"} {
		got := e.Execute(context.Background(), llm.ToolCall{ID: "x", Name: name, Arguments: `{}`})
		if !got.IsError {
			t.Fatalf("%s should be an error", name)
		}
	}
}
