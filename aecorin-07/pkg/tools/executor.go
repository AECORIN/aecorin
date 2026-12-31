package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aecorin/aecorin/pkg/llm"
)

type Executor struct {
	registry *Registry
	timeout  time.Duration
}

func NewExecutor(registry *Registry, timeout time.Duration) (*Executor, error) {
	if registry == nil {
		return nil, fmt.Errorf("tool registry is required")
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &Executor{registry: registry, timeout: timeout}, nil
}
func (e *Executor) Execute(ctx context.Context, call llm.ToolCall) (result llm.ToolResult) {
	result = llm.ToolResult{CallID: call.ID, Name: call.Name}
	defer func() {
		if recovered := recover(); recovered != nil {
			result.Output = fmt.Sprintf("tool panic: %v", recovered)
			result.IsError = true
		}
	}()
	tool, err := e.registry.Get(call.Name)
	if err != nil {
		result.Output = err.Error()
		result.IsError = true
		return
	}
	args, err := ValidateArguments(tool.Spec.Parameters, call.Arguments)
	if err != nil {
		result.Output = "invalid tool arguments: " + err.Error()
		result.IsError = true
		return
	}
	toolCtx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	value, err := tool.Handler(toolCtx, args)
	if err != nil {
		result.Output = err.Error()
		result.IsError = true
		return
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		result.Output = "encode tool result: " + err.Error()
		result.IsError = true
		return
	}
	result.Output = string(encoded)
	return
}
