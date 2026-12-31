package gateway_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aecorin/aecorin/pkg/gateway"
	"github.com/aecorin/aecorin/pkg/llm"
	"github.com/aecorin/aecorin/pkg/provider/claude"
	"github.com/aecorin/aecorin/pkg/provider/gemini"
	"github.com/aecorin/aecorin/pkg/provider/openai"
)

func TestGatewayRoutesToOpenAIProvider(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			t.Fatalf("unexpected upstream path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Fatalf("missing provider authorization header")
		}
		var body struct {
			Model        string `json:"model"`
			Instructions string `json:"instructions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Model != "upstream-model-x" || body.Instructions != "Be concise" {
			t.Fatalf("unexpected mapped request: %+v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"id":"resp_123","model":"upstream-model-x","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Hello from OpenAI adapter"}]}]}`)
	}))
	defer upstream.Close()

	providers := gateway.NewProviderRegistry()
	if err := providers.Register("openai", openai.New(openai.Config{APIKey: "test-key", BaseURL: upstream.URL})); err != nil {
		t.Fatal(err)
	}
	models := gateway.NewModelRegistry()
	if err := models.Register("public-fast", gateway.ModelRoute{Provider: "openai", Model: "upstream-model-x"}); err != nil {
		t.Fatal(err)
	}
	server, err := gateway.NewServer(providers, models, gateway.Config{RequestTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(server.Handler())
	defer api.Close()

	body := `{"model":"public-fast","messages":[{"role":"system","content":"Be concise"},{"role":"user","content":"Hi"}]}`
	response, err := http.Post(api.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	var result struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Model != "public-fast" || len(result.Choices) != 1 || result.Choices[0].Message.Content != "Hello from OpenAI adapter" {
		t.Fatalf("unexpected response: %+v", result)
	}
}

func TestGatewaySSEProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("expected SSE Accept header, got %q", r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"Hello \"}\n\n")
		_, _ = fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"stream\"}\n\n")
		_, _ = fmt.Fprint(w, "event: response.completed\ndata: {\"type\":\"response.completed\"}\n\n")
	}))
	defer upstream.Close()
	api := makeTestServer(t, openai.New(openai.Config{APIKey: "test-key", BaseURL: upstream.URL}), "openai", "public-stream", "upstream-stream")
	defer api.Close()

	body := `{"model":"public-stream","stream":true,"messages":[{"role":"user","content":"Hi"}]}`
	response, err := http.Post(api.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(response.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("unexpected stream response: status=%d content-type=%q", response.StatusCode, response.Header.Get("Content-Type"))
	}
	streamBytes, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	stream := string(streamBytes)
	for _, expected := range []string{`"model":"public-stream"`, `"content":"Hello "`, `"content":"stream"`, `"finish_reason":"stop"`, "data: [DONE]"} {
		if !strings.Contains(stream, expected) {
			t.Fatalf("stream missing %q: %s", expected, stream)
		}
	}
}

func TestGatewaySupportsSecondProviderAdapter(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Fatalf("unexpected Claude path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer claude-test-key" {
			t.Fatalf("missing Claude API key header")
		}
		_, _ = fmt.Fprint(w, `{"type":"message","id":"msg_1","model":"claude-upstream","stop_reason":"end_turn","content":[{"type":"text","text":"Hello from Claude adapter"}]}`)
	}))
	defer upstream.Close()
	api := makeTestServer(t, claude.New(claude.Config{APIKey: "claude-test-key", BaseURL: upstream.URL}), "claude", "public-reasoning", "claude-upstream")
	defer api.Close()
	body := `{"model":"public-reasoning","messages":[{"role":"user","content":"Hi"}]}`
	response, err := http.Post(api.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	var result struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if len(result.Choices) != 1 || result.Choices[0].Message.Content != "Hello from Claude adapter" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestGatewaySupportsGeminiProviderAdapter(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta/models/gemini-upstream:generateContent" {
			t.Fatalf("unexpected Gemini path: %s", r.URL.Path)
		}
		if r.Header.Get("x-goog-api-key") != "gemini-test-key" {
			t.Fatalf("missing Gemini API key header")
		}
		_, _ = fmt.Fprint(w, `{"responseId":"gemini-resp","modelVersion":"gemini-upstream","candidates":[{"content":{"parts":[{"text":"Hello from Gemini adapter"}]},"finishReason":"STOP"}]}`)
	}))
	defer upstream.Close()
	api := makeTestServer(t, gemini.New(gemini.Config{APIKey: "gemini-test-key", BaseURL: upstream.URL}), "gemini", "public-gemini", "gemini-upstream")
	defer api.Close()
	body := `{"model":"public-gemini","messages":[{"role":"user","content":"Hi"}]}`
	response, err := http.Post(api.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	var result struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if len(result.Choices) != 1 || result.Choices[0].Message.Content != "Hello from Gemini adapter" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestGatewayErrorsAreOpenAICompatible(t *testing.T) {
	api := makeTestServer(t, openai.New(openai.Config{APIKey: "test-key", BaseURL: "http://127.0.0.1:1"}), "openai", "known", "upstream")
	defer api.Close()

	request := func(body string) *http.Response {
		t.Helper()
		response, err := http.Post(api.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	unknown := request(`{"model":"missing","messages":[{"role":"user","content":"Hi"}]}`)
	defer unknown.Body.Close()
	if unknown.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown model status = %d", unknown.StatusCode)
	}
	var unknownBody apiErrorFixture
	if err := json.NewDecoder(unknown.Body).Decode(&unknownBody); err != nil {
		t.Fatal(err)
	}
	if unknownBody.Error.Code != "model_not_found" {
		t.Fatalf("unexpected error: %+v", unknownBody)
	}

	badRole := request(`{"model":"known","messages":[{"role":"tool","content":"Hi"}]}`)
	defer badRole.Body.Close()
	if badRole.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad role status = %d", badRole.StatusCode)
	}

	upstreamErr := request(`{"model":"known","messages":[{"role":"user","content":"Hi"}]}`)
	defer upstreamErr.Body.Close()
	if upstreamErr.StatusCode != http.StatusBadGateway {
		t.Fatalf("upstream failure status = %d", upstreamErr.StatusCode)
	}
}

type apiErrorFixture struct {
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
}

func makeTestServer(t *testing.T, provider llm.Model, providerName, alias, upstreamModel string) *httptest.Server {
	t.Helper()
	providers := gateway.NewProviderRegistry()
	if err := providers.Register(providerName, provider); err != nil {
		t.Fatal(err)
	}
	models := gateway.NewModelRegistry()
	if err := models.Register(alias, gateway.ModelRoute{Provider: providerName, Model: upstreamModel}); err != nil {
		t.Fatal(err)
	}
	server, err := gateway.NewServer(providers, models, gateway.Config{RequestTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(server.Handler())
}
