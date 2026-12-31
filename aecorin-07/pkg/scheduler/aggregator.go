package scheduler

import (
	"context"
	"fmt"
	"strings"
)

type TextAggregator struct{}

func (TextAggregator) Aggregate(ctx context.Context, request Request, results []Result) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "任务：%s\n", request.Goal)
	for i, result := range results {
		fmt.Fprintf(&b, "%d. [%s] %s", i+1, result.Worker, result.Output)
		if result.Error != "" {
			fmt.Fprintf(&b, "（失败：%s）", result.Error)
		}
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String()), nil
}
