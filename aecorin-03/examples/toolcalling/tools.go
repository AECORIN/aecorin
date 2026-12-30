package toolcalling

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aecorin/aecorin/pkg/llm"
	"github.com/aecorin/aecorin/pkg/tools"
)

func Register(registry *tools.Registry) error {
	timeSchema := json.RawMessage(`{"type":"object","properties":{"timezone":{"type":"string","description":"IANA timezone, for example Asia/Shanghai"}},"required":["timezone"],"additionalProperties":false}`)
	if err := registry.Register(tools.Tool{Spec: llm.ToolDefinition{Name: "get_current_time", Description: "Get the current local time in an IANA timezone", Parameters: timeSchema}, Handler: func(_ context.Context, args map[string]any) (any, error) {
		zone := args["timezone"].(string)
		loc, err := time.LoadLocation(zone)
		if err != nil {
			return nil, fmt.Errorf("unknown timezone %q", zone)
		}
		now := time.Now().In(loc)
		return map[string]string{"timezone": zone, "time": now.Format(time.RFC3339), "weekday": now.Weekday().String()}, nil
	}}); err != nil {
		return err
	}
	calcSchema := json.RawMessage(`{"type":"object","properties":{"operation":{"type":"string","enum":["add","subtract","multiply","divide"]},"a":{"type":"number"},"b":{"type":"number"}},"required":["operation","a","b"],"additionalProperties":false}`)
	return registry.Register(tools.Tool{Spec: llm.ToolDefinition{Name: "calculate", Description: "Calculate two numbers using add, subtract, multiply, or divide", Parameters: calcSchema}, Handler: func(_ context.Context, args map[string]any) (any, error) {
		a := args["a"].(json.Number)
		b := args["b"].(json.Number)
		x, _ := a.Float64()
		y, _ := b.Float64()
		var value float64
		switch args["operation"] {
		case "add":
			value = x + y
		case "subtract":
			value = x - y
		case "multiply":
			value = x * y
		case "divide":
			if y == 0 {
				return nil, fmt.Errorf("division by zero")
			}
			value = x / y
		default:
			return nil, fmt.Errorf("unsupported operation")
		}
		return map[string]any{"result": value}, nil
	}})
}
