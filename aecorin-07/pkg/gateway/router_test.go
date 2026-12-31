package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aecorin/aecorin/pkg/provider/openai"
	"github.com/aecorin/aecorin/pkg/router"
)

func TestAutoRoutingFallsBackAcrossRealProviderAdapters(t *testing.T) {
	var primaryCalls, fallbackCalls atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryCalls.Add(1)
		http.Error(w, `{"error":{"message":"temporarily unavailable"}}`, http.StatusServiceUnavailable)
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackCalls.Add(1)
		if r.URL.Path != "/v1/responses" {
			t.Errorf("path = %q", r.URL.Path)
		}
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Model != "fallback-upstream" {
			t.Errorf("upstream model = %q", body.Model)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"id":"resp-fallback","model":"fallback-upstream","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"served by fallback"}]}]}`)
	}))
	defer fallback.Close()

	modelRouter, err := router.New(router.Config{DefaultStrategy: router.StrategyPriority, FailureThreshold: 1, Cooldown: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if err := modelRouter.Register(router.Model{
		Name: "primary", ProviderName: "openai-primary", UpstreamModel: "primary-upstream",
		Client:       openai.New(openai.Config{APIKey: "test-primary", BaseURL: primary.URL}),
		Capabilities: []router.Capability{router.CapabilityText}, Priority: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := modelRouter.Register(router.Model{
		Name: "fallback", ProviderName: "openai-fallback", UpstreamModel: "fallback-upstream",
		Client:       openai.New(openai.Config{APIKey: "test-fallback", BaseURL: fallback.URL}),
		Capabilities: []router.Capability{router.CapabilityText}, Priority: 2,
	}); err != nil {
		t.Fatal(err)
	}

	server, err := NewServer(NewProviderRegistry(), NewModelRegistry(), Config{RequestTimeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	server.SetRouter(modelRouter)
	api := httptest.NewServer(server.Handler())
	defer api.Close()

	response, err := http.Post(api.URL+"/v1/chat/completions", "application/json", strings.NewReader(`{"model":"auto","task":"general","messages":[{"role":"user","content":"hello"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	var result struct {
		Choices []struct {
			Message chatMessage `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if len(result.Choices) != 1 || result.Choices[0].Message.Content != "served by fallback" {
		t.Fatalf("unexpected response: %+v", result)
	}
	if primaryCalls.Load() != 1 || fallbackCalls.Load() != 1 {
		t.Fatalf("primary=%d fallback=%d", primaryCalls.Load(), fallbackCalls.Load())
	}
	statuses := modelRouter.Status()
	if len(statuses) != 2 || statuses[0].Name != "fallback" || !statuses[0].Healthy || statuses[1].Healthy {
		t.Fatalf("unexpected health statuses: %+v", statuses)
	}
}

func TestAutoRoutingSSEUsesProviderStreamAdapter(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hello stream\"}\n\n")
		_, _ = fmt.Fprint(w, "event: response.completed\ndata: {\"type\":\"response.completed\"}\n\n")
	}))
	defer upstream.Close()
	modelRouter, err := router.New(router.Config{DefaultStrategy: router.StrategyPriority})
	if err != nil {
		t.Fatal(err)
	}
	if err := modelRouter.Register(router.Model{
		Name: "stream-model", ProviderName: "openai", UpstreamModel: "stream-upstream",
		Client:       openai.New(openai.Config{APIKey: "test-key", BaseURL: upstream.URL}),
		Capabilities: []router.Capability{router.CapabilityText, router.CapabilityStreaming}, Priority: 1,
	}); err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(NewProviderRegistry(), NewModelRegistry(), Config{RequestTimeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	server.SetRouter(modelRouter)
	api := httptest.NewServer(server.Handler())
	defer api.Close()
	response, err := http.Post(api.URL+"/v1/chat/completions", "application/json", strings.NewReader(`{"model":"auto","stream":true,"messages":[{"role":"user","content":"hello"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "hello stream") || !strings.Contains(string(body), "[DONE]") {
		t.Fatalf("unexpected SSE body: %s", string(body))
	}
}
