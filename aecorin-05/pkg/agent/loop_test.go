package agent

import (
	"context"
	"encoding/json"
	"github.com/aecorin/aecorin/pkg/llm"
	"github.com/aecorin/aecorin/pkg/tools"
	"testing"
)

type scriptedModel struct{ round int }

func (m *scriptedModel) GenerateWithTools(_ context.Context, req llm.Request, defs []llm.ToolDefinition) (llm.Response, error) {
	m.round++
	if m.round == 1 {
		return llm.Response{ToolCalls: []llm.ToolCall{{ID: "call-1", Name: "get_time", Arguments: `{}`}}}, nil
	}
	if len(req.ToolHistory) != 1 || req.ToolHistory[0].Result.Output == "" {
		return llm.Response{}, nil
	}
	return llm.Response{Content: "任务完成"}, nil
}
func TestLoopExecutesToolAndReturnsFinalAnswer(t *testing.T) {
	r := tools.NewRegistry()
	_ = r.Register(tools.Tool{Spec: llm.ToolDefinition{Name: "get_time", Parameters: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)}, Handler: func(context.Context, map[string]any) (any, error) { return map[string]string{"time": "12:00"}, nil }})
	model := &scriptedModel{}
	loop, err := NewLoop(model, r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := loop.Run(context.Background(), llm.Request{Model: "test", Messages: []llm.Message{{Role: "user", Content: "现在几点"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != "任务完成" || got.ToolCalls != 1 || got.Rounds != 2 {
		t.Fatalf("unexpected result: %+v", got)
	}
}
