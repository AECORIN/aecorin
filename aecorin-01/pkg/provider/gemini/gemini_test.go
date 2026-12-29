package gemini

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aecorin/aecorin/pkg/llm"
)

func TestGenerateUsesGeminiProtocol(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta/models/test-model:generateContent" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("x-goog-api-key") != "test-key" {
			t.Fatalf("unexpected x-goog-api-key: %q", r.Header.Get("x-goog-api-key"))
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["systemInstruction"] == nil || body["generationConfig"] == nil {
			t.Fatalf("missing Gemini request fields: %#v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"responseId":"gem_1","modelVersion":"test-model","candidates":[{"content":{"parts":[{"text":"hello from Gemini"}]},"finishReason":"STOP"}]}`))
	}))
	defer server.Close()

	provider := New(Config{APIKey: "test-key", BaseURL: server.URL})
	response, err := provider.Generate(context.Background(), llm.Request{
		Model: "test-model", System: "answer directly",
		Messages: []llm.Message{{Role: "user", Content: "hello"}, {Role: "assistant", Content: "Hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.Content != "hello from Gemini" || response.ID != "gem_1" || response.FinishReason != "STOP" {
		t.Fatalf("unexpected response: %+v", response)
	}
}

func TestStreamParsesGeminiSSE(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("alt") != "sse" {
			t.Fatalf("expected alt=sse, got %q", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"Gemini \"}]},\"finishReason\":\"STOP\"}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"stream\"}]},\"finishReason\":\"STOP\"}]}\n\n"))
	}))
	defer server.Close()

	provider := New(Config{APIKey: "test-key", BaseURL: server.URL})
	var got string
	err := provider.Stream(context.Background(), llm.Request{Model: "test-model", Messages: []llm.Message{{Role: "user", Content: "hello"}}}, func(chunk llm.Chunk) error {
		got += chunk.Text
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != "Gemini stream" {
		t.Fatalf("unexpected streamed text: %q", got)
	}
}
