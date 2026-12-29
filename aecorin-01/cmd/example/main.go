package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/aecorin/aecorin/pkg/llm"
	"github.com/aecorin/aecorin/pkg/provider/claude"
	"github.com/aecorin/aecorin/pkg/provider/gemini"
	"github.com/aecorin/aecorin/pkg/provider/openai"
)

func main() {
	stream := flag.Bool("stream", false, "print the model response as SSE text chunks arrive")
	flag.Parse()

	providerName := strings.ToLower(envOr("AECORIN_PROVIDER", "openai"))
	modelName, provider, err := configuredProvider(providerName)
	if err != nil {
		log.Fatal(err)
	}

	registry := llm.NewRegistry()
	if err := registry.Register(providerName, provider); err != nil {
		log.Fatal(err)
	}
	client, err := llm.NewClient(registry, llm.ClientOptions{
		Timeout: 75 * time.Second,
		Retry: llm.RetryConfig{
			MaxAttempts: 3,
			BaseDelay:   300 * time.Millisecond,
			MaxDelay:    2 * time.Second,
		},
	})
	if err != nil {
		log.Fatal(err)
	}

	request := llm.Request{
		Model:  modelName,
		System: "You are a concise assistant.",
		Messages: []llm.Message{{
			Role:    "user",
			Content: "Explain why a unified model interface is useful in one paragraph.",
		}},
		MaxTokens: 300,
	}
	ctx := context.Background()

	if *stream {
		err = client.Stream(ctx, providerName, request, func(chunk llm.Chunk) error {
			fmt.Print(chunk.Text)
			return nil
		})
		fmt.Println()
	} else {
		var response llm.Response
		response, err = client.Generate(ctx, providerName, request)
		if err == nil {
			fmt.Println(response.Content)
		}
	}
	if err != nil {
		log.Fatal(err)
	}
}

func configuredProvider(name string) (string, llm.Model, error) {
	switch name {
	case "openai":
		model := os.Getenv("OPENAI_MODEL")
		return model, openai.New(openai.Config{APIKey: os.Getenv("OPENAI_API_KEY")}), required(model, "OPENAI_MODEL")
	case "claude":
		model := os.Getenv("CLAUDE_MODEL")
		return model, claude.New(claude.Config{APIKey: os.Getenv("ANTHROPIC_API_KEY")}), required(model, "CLAUDE_MODEL")
	case "gemini":
		model := os.Getenv("GEMINI_MODEL")
		return model, gemini.New(gemini.Config{APIKey: os.Getenv("GEMINI_API_KEY")}), required(model, "GEMINI_MODEL")
	default:
		return "", nil, fmt.Errorf("unknown provider %q: choose openai, claude, or gemini", name)
	}
}

func required(value, name string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s must be set", name)
	}
	return nil
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
