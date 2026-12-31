package main

import (
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/aecorin/aecorin/pkg/gateway"
	"github.com/aecorin/aecorin/pkg/provider/claude"
	"github.com/aecorin/aecorin/pkg/provider/gemini"
	"github.com/aecorin/aecorin/pkg/provider/openai"
)

func main() {
	providers := gateway.NewProviderRegistry()
	models := gateway.NewModelRegistry()
	registerOpenAI(providers, models)
	registerClaude(providers, models)
	registerGemini(providers, models)
	if len(models.Aliases()) == 0 {
		log.Fatal("configure at least one provider API key and model; see .env.example")
	}

	server, err := gateway.NewServer(providers, models, gateway.Config{RequestTimeout: 90 * time.Second, MaxBodyBytes: 1 << 20})
	if err != nil {
		log.Fatal(err)
	}
	address := env("AECORIN_GATEWAY_ADDR", ":8080")
	log.Printf("Aecorin AI Gateway listening on %s; models=%s", address, strings.Join(models.Aliases(), ","))
	if err := http.ListenAndServe(address, server.Handler()); err != nil {
		log.Fatal(err)
	}
}

func registerOpenAI(providers *gateway.ProviderRegistry, models *gateway.ModelRegistry) {
	key, model := os.Getenv("OPENAI_API_KEY"), os.Getenv("OPENAI_MODEL")
	if key == "" || model == "" {
		return
	}
	if err := providers.Register("openai", openai.New(openai.Config{APIKey: key, BaseURL: os.Getenv("OPENAI_BASE_URL")})); err != nil {
		log.Fatal(err)
	}
	registerModel(models, env("OPENAI_PUBLIC_NAME", "openai-default"), "openai", model)
}

func registerClaude(providers *gateway.ProviderRegistry, models *gateway.ModelRegistry) {
	key, model := os.Getenv("CLAUDE_API_KEY"), os.Getenv("CLAUDE_MODEL")
	if key == "" || model == "" {
		return
	}
	if err := providers.Register("claude", claude.New(claude.Config{APIKey: key, BaseURL: os.Getenv("CLAUDE_BASE_URL")})); err != nil {
		log.Fatal(err)
	}
	registerModel(models, env("CLAUDE_PUBLIC_NAME", "claude-default"), "claude", model)
}

func registerGemini(providers *gateway.ProviderRegistry, models *gateway.ModelRegistry) {
	key, model := os.Getenv("GEMINI_API_KEY"), os.Getenv("GEMINI_MODEL")
	if key == "" || model == "" {
		return
	}
	if err := providers.Register("gemini", gemini.New(gemini.Config{APIKey: key, BaseURL: os.Getenv("GEMINI_BASE_URL")})); err != nil {
		log.Fatal(err)
	}
	registerModel(models, env("GEMINI_PUBLIC_NAME", "gemini-default"), "gemini", model)
}

func registerModel(registry *gateway.ModelRegistry, alias, provider, upstreamModel string) {
	if err := registry.Register(alias, gateway.ModelRoute{Provider: provider, Model: upstreamModel}); err != nil {
		log.Fatal(err)
	}
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
