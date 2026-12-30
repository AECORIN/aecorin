package agent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aecorin/aecorin/pkg/llm"
	"github.com/aecorin/aecorin/pkg/tools"
)

type Options struct {
	MaxRounds    int
	MaxToolCalls int
}
type Result struct {
	Content   string
	Rounds    int
	ToolCalls int
	History   []llm.ToolExchange
}
type Loop struct {
	model    llm.ToolModel
	registry *tools.Registry
	executor *tools.Executor
	options  Options
}

func NewLoop(model llm.ToolModel, registry *tools.Registry, options Options) (*Loop, error) {
	if model == nil {
		return nil, errors.New("tool-capable model is required")
	}
	if registry == nil {
		return nil, errors.New("tool registry is required")
	}
	if options.MaxRounds <= 0 {
		options.MaxRounds = 8
	}
	if options.MaxToolCalls <= 0 {
		options.MaxToolCalls = 16
	}
	executor, err := tools.NewExecutor(registry, 10*time.Second)
	if err != nil {
		return nil, err
	}
	return &Loop{model: model, registry: registry, executor: executor, options: options}, nil
}
func (l *Loop) Run(ctx context.Context, request llm.Request) (Result, error) {
	if err := request.Validate(); err != nil {
		return Result{}, err
	}
	result := Result{History: make([]llm.ToolExchange, 0)}
	definitions := l.registry.List()
	for round := 1; round <= l.options.MaxRounds; round++ {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		response, err := l.model.GenerateWithTools(ctx, request, definitions)
		if err != nil {
			return result, fmt.Errorf("model round %d: %w", round, err)
		}
		result.Rounds = round
		if len(response.ToolCalls) == 0 {
			result.Content = response.Content
			return result, nil
		}
		for _, call := range response.ToolCalls {
			if result.ToolCalls >= l.options.MaxToolCalls {
				return result, fmt.Errorf("maximum tool call limit (%d) reached", l.options.MaxToolCalls)
			}
			if call.ID == "" {
				return result, errors.New("model returned tool call without an id")
			}
			toolResult := l.executor.Execute(ctx, call)
			result.History = append(result.History, llm.ToolExchange{Call: call, Result: toolResult})
			result.ToolCalls++
		}
		request.ToolHistory = append([]llm.ToolExchange(nil), result.History...)
	}
	return result, fmt.Errorf("maximum agent rounds (%d) reached", l.options.MaxRounds)
}
