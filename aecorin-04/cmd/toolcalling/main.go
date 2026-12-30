package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/aecorin/aecorin/examples/toolcalling"
	"github.com/aecorin/aecorin/pkg/agent"
	"github.com/aecorin/aecorin/pkg/llm"
	"github.com/aecorin/aecorin/pkg/provider/openai"
	"github.com/aecorin/aecorin/pkg/tools"
)

func main() {
	key := os.Getenv("OPENAI_API_KEY")
	modelName := os.Getenv("OPENAI_MODEL")
	if key == "" || modelName == "" {
		log.Fatal("OPENAI_API_KEY and OPENAI_MODEL are required")
	}
	registry := tools.NewRegistry()
	if err := toolcalling.Register(registry); err != nil {
		log.Fatal(err)
	}
	model := openai.New(openai.Config{APIKey: key})
	loop, err := agent.NewLoop(model, registry, agent.Options{MaxRounds: 8, MaxToolCalls: 12})
	if err != nil {
		log.Fatal(err)
	}
	prompt := strings.Join(os.Args[1:], " ")
	if prompt == "" {
		prompt = "请查询 Asia/Shanghai 当前时间，并计算 128 乘以 36。请解释计算结果。"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	result, err := loop.Run(ctx, llm.Request{Model: modelName, System: "你是 Aecorin 助手。需要实时信息或计算时，优先调用提供的工具。不要伪造工具结果。", Messages: []llm.Message{{Role: "user", Content: prompt}}, MaxTokens: 1200})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result.Content)
	fmt.Printf("\n[rounds=%d tool_calls=%d]\n", result.Rounds, result.ToolCalls)
}
