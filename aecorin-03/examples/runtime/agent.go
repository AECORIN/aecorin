package runtimeexample

import (
	"context"
	"fmt"
	"strings"
	"time"

	agentruntime "github.com/aecorin/aecorin/pkg/runtime"
)

func Register(registry *agentruntime.Registry) error {
	return registry.Register(agentruntime.Definition{
		Name:        "text_assistant",
		Description: "A small example agent that processes a text task.",
		Handler: func(ctx context.Context, input string) (string, error) {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
			return fmt.Sprintf("已处理任务：%s", strings.TrimSpace(input)), nil
		},
	})
}
