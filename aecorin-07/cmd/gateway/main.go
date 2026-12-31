package main

import (
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/aecorin/aecorin/pkg/gateway"
	"github.com/aecorin/aecorin/pkg/llm"
	"github.com/aecorin/aecorin/pkg/provider/claude"
	"github.com/aecorin/aecorin/pkg/provider/gemini"
	"github.com/aecorin/aecorin/pkg/provider/openai"
	"github.com/aecorin/aecorin/pkg/router"
)

func main() {
	providers := gateway.NewProviderRegistry()
	models := gateway.NewModelRegistry()
	modelRouter, err := router.New(router.Config{
		DefaultStrategy:  router.Strategy(env("AECORIN_ROUTING_STRATEGY", "balanced")),
		FailureThreshold: envInt("AECORIN_ROUTING_FAILURE_THRESHOLD", 2),
		Cooldown:         envDuration("AECORIN_ROUTING_COOLDOWN", 30*time.Second),
		Rules: []router.Rule{
			{Task: "code", Strategy: router.Strategy(env("AECORIN_CODE_STRATEGY", "balanced")), RequiredCapabilities: []router.Capability{router.CapabilityCode}},
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	registerOpenAI(providers, models, modelRouter)
	registerClaude(providers, models, modelRouter)
	registerGemini(providers, models, modelRouter)
	if len(models.Aliases()) == 0 {
		log.Fatal("configure at least one provider API key and model; see .env.example")
	}

	server, err := gateway.NewServer(providers, models, gateway.Config{RequestTimeout: 90 * time.Second, MaxBodyBytes: 1 << 20})
	if err != nil {
		log.Fatal(err)
	}
	server.SetRouter(modelRouter)
	address := env("AECORIN_GATEWAY_ADDR", ":8080")
	log.Printf("Aecorin AI Gateway listening on %s; models=%s; auto-routing=%s", address, strings.Join(models.Aliases(), ","), env("AECORIN_ROUTING_STRATEGY", "balanced"))
	if err := http.ListenAndServe(address, server.Handler()); err != nil {
		log.Fatal(err)
	}
}

func registerOpenAI(providers *gateway.ProviderRegistry, models *gateway.ModelRegistry, routes *router.Router) {
	key, model := os.Getenv("OPENAI_API_KEY"), os.Getenv("OPENAI_MODEL")
	if key == "" || model == "" {
		return
	}
	provider := openai.New(openai.Config{APIKey: key, BaseURL: os.Getenv("OPENAI_BASE_URL")})
	registerProvider(providers, models, routes, "openai", env("OPENAI_PUBLIC_NAME", "openai-default"), model, provider, "OPENAI")
}

func registerClaude(providers *gateway.ProviderRegistry, models *gateway.ModelRegistry, routes *router.Router) {
	key, model := os.Getenv("CLAUDE_API_KEY"), os.Getenv("CLAUDE_MODEL")
	if key == "" || model == "" {
		return
	}
	provider := claude.New(claude.Config{APIKey: key, BaseURL: os.Getenv("CLAUDE_BASE_URL")})
	registerProvider(providers, models, routes, "claude", env("CLAUDE_PUBLIC_NAME", "claude-default"), model, provider, "CLAUDE")
}

func registerGemini(providers *gateway.ProviderRegistry, models *gateway.ModelRegistry, routes *router.Router) {
	key, model := os.Getenv("GEMINI_API_KEY"), os.Getenv("GEMINI_MODEL")
	if key == "" || model == "" {
		return
	}
	provider := gemini.New(gemini.Config{APIKey: key, BaseURL: os.Getenv("GEMINI_BASE_URL")})
	registerProvider(providers, models, routes, "gemini", env("GEMINI_PUBLIC_NAME", "gemini-default"), model, provider, "GEMINI")
}

func registerProvider(providers *gateway.ProviderRegistry, models *gateway.ModelRegistry, routes *router.Router, providerName, publicName, upstreamModel string, provider llm.Model, prefix string) {
	if err := providers.Register(providerName, provider); err != nil {
		log.Fatal(err)
	}
	if err := models.Register(publicName, gateway.ModelRoute{Provider: providerName, Model: upstreamModel}); err != nil {
		log.Fatal(err)
	}
	capabilities := parseCapabilities(env(prefix+"_CAPABILITIES", "text,streaming"))
	if err := routes.Register(router.Model{
		Name: publicName, ProviderName: providerName, UpstreamModel: upstreamModel, Client: provider,
		Capabilities:    capabilities,
		InputCostPer1M:  envFloat(prefix+"_INPUT_COST_PER_1M", 0),
		OutputCostPer1M: envFloat(prefix+"_OUTPUT_COST_PER_1M", 0),
		Priority:        envInt(prefix+"_PRIORITY", 100),
	}); err != nil {
		log.Fatal(err)
	}
}

func parseCapabilities(value string) []router.Capability {
	var result []router.Capability
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(strings.ToLower(item))
		if item != "" {
			result = append(result, router.Capability(item))
		}
	}
	return result
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
func envInt(name string, fallback int) int {
	value, err := strconv.Atoi(os.Getenv(name))
	if err != nil {
		return fallback
	}
	return value
}
func envFloat(name string, fallback float64) float64 {
	value, err := strconv.ParseFloat(os.Getenv(name), 64)
	if err != nil {
		return fallback
	}
	return value
}
func envDuration(name string, fallback time.Duration) time.Duration {
	value, err := time.ParseDuration(os.Getenv(name))
	if err != nil {
		return fallback
	}
	return value
}
