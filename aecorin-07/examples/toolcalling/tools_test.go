package toolcalling

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/aecorin/aecorin/pkg/llm"
	"github.com/aecorin/aecorin/pkg/tools"
)

func TestExampleToolsRegisterAndRun(t *testing.T) {
	registry := tools.NewRegistry()
	if err := Register(registry); err != nil {
		t.Fatal(err)
	}
	if got := len(registry.List()); got != 2 {
		t.Fatalf("registered tools=%d, want 2", got)
	}
	executor, err := tools.NewExecutor(registry, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	calc := executor.Execute(context.Background(), llm.ToolCall{ID: "calc-1", Name: "calculate", Arguments: `{"operation":"multiply","a":128,"b":36}`})
	if calc.IsError {
		t.Fatalf("calculate failed: %s", calc.Output)
	}
	var calcResult map[string]float64
	if err := json.Unmarshal([]byte(calc.Output), &calcResult); err != nil {
		t.Fatal(err)
	}
	if calcResult["result"] != 4608 {
		t.Fatalf("result=%v", calcResult["result"])
	}
	clock := executor.Execute(context.Background(), llm.ToolCall{ID: "time-1", Name: "get_current_time", Arguments: `{"timezone":"Asia/Shanghai"}`})
	if clock.IsError {
		t.Fatalf("get_current_time failed: %s", clock.Output)
	}
	var timeResult map[string]string
	if err := json.Unmarshal([]byte(clock.Output), &timeResult); err != nil {
		t.Fatal(err)
	}
	if timeResult["timezone"] != "Asia/Shanghai" || timeResult["time"] == "" {
		t.Fatalf("unexpected time result: %#v", timeResult)
	}
}

func TestCalculateRejectsDivisionByZero(t *testing.T) {
	registry := tools.NewRegistry()
	if err := Register(registry); err != nil {
		t.Fatal(err)
	}
	executor, _ := tools.NewExecutor(registry, time.Second)
	got := executor.Execute(context.Background(), llm.ToolCall{ID: "div-1", Name: "calculate", Arguments: `{"operation":"divide","a":1,"b":0}`})
	if !got.IsError {
		t.Fatal("expected division by zero error")
	}
}
