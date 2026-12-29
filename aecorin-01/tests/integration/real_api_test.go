package integration_test

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aecorin/aecorin/pkg/llm"
	"github.com/aecorin/aecorin/pkg/provider/claude"
	"github.com/aecorin/aecorin/pkg/provider/gemini"
	"github.com/aecorin/aecorin/pkg/provider/openai"
)

func TestRealAPI_OpenAI(t *testing.T) {
	key, modelName := os.Getenv("OPENAI_API_KEY"), os.Getenv("OPENAI_MODEL")
	if key == "" || modelName == "" {
		t.Skip("set OPENAI_API_KEY and OPENAI_MODEL to run the real OpenAI API test")
	}
	runRealProviderTest(t, "openai", modelName, openai.New(openai.Config{APIKey: key}))
}

func TestRealAPI_Claude(t *testing.T) {
	key, modelName := os.Getenv("ANTHROPIC_API_KEY"), os.Getenv("CLAUDE_MODEL")
	if key == "" || modelName == "" {
		t.Skip("set ANTHROPIC_API_KEY and CLAUDE_MODEL to run the real Claude API test")
	}
	runRealProviderTest(t, "claude", modelName, claude.New(claude.Config{APIKey: key}))
}

func TestRealAPI_Gemini(t *testing.T) {
	key, modelName := os.Getenv("GEMINI_API_KEY"), os.Getenv("GEMINI_MODEL")
	if key == "" || modelName == "" {
		t.Skip("set GEMINI_API_KEY and GEMINI_MODEL to run the real Gemini API test")
	}
	runRealProviderTest(t, "gemini", modelName, gemini.New(gemini.Config{APIKey: key}))
}

func runRealProviderTest(t *testing.T, name, modelName string, provider llm.Model) {
	t.Helper()
	t.Logf("real API environment: OS=%s ARCH=%s Go=%s provider=%s model=%s", runtime.GOOS, runtime.GOARCH, runtime.Version(), name, modelName)
	registry := llm.NewRegistry()
	if err := registry.Register(name, provider); err != nil {
		t.Fatal(err)
	}
	client, err := llm.NewClient(registry, llm.ClientOptions{
		Timeout: 90 * time.Second,
		Retry:   llm.RetryConfig{MaxAttempts: 2, BaseDelay: 500 * time.Millisecond, MaxDelay: 2 * time.Second},
	})
	if err != nil {
		t.Fatal(err)
	}
	request := llm.Request{
		Model:     modelName,
		System:    "Reply briefly.",
		Messages:  []llm.Message{{Role: "user", Content: "Reply with the exact text AECORIN_REAL_API_OK"}},
		MaxTokens: 80,
	}
	ctx := context.Background()
	response, err := client.Generate(ctx, name, request)
	if err != nil {
		t.Fatalf("real Generate request failed: %v", err)
	}
	if !strings.Contains(response.Content, "AECORIN_REAL_API_OK") {
		t.Fatalf("Generate response did not contain expected marker: %q", response.Content)
	}

	var streamed strings.Builder
	if err := client.Stream(ctx, name, request, func(chunk llm.Chunk) error {
		streamed.WriteString(chunk.Text)
		return nil
	}); err != nil {
		t.Fatalf("real Stream request failed: %v", err)
	}
	if !strings.Contains(streamed.String(), "AECORIN_REAL_API_OK") {
		t.Fatalf("Stream response did not contain expected marker: %q", streamed.String())
	}
}
