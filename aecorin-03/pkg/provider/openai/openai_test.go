package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aecorin/aecorin/pkg/llm"
)

func TestGenerateUsesResponsesProtocol(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Fatalf("unexpected Authorization: %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["model"] != "test-model" || body["max_output_tokens"] != float64(80) {
			t.Fatalf("unexpected request body: %#v", body)
		}
		if body["instructions"] != "be concise" {
			t.Fatalf("missing instructions: %#v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_1","model":"test-model","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"hello from openai"}]}]}`))
	}))
	defer server.Close()

	provider := New(Config{APIKey: "test-key", BaseURL: server.URL})
	response, err := provider.Generate(context.Background(), llm.Request{
		Model: "test-model", System: "be concise", MaxTokens: 80,
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.Content != "hello from openai" || response.ID != "resp_1" {
		t.Fatalf("unexpected response: %+v", response)
	}
}

func TestStreamParsesResponsesSSE(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "text/event-stream" {
			t.Fatalf("unexpected Accept header: %q", r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hello \"}\n\n"))
		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"world\"}\n\n"))
		_, _ = w.Write([]byte("event: response.completed\ndata: {\"type\":\"response.completed\"}\n\n"))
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
	if got != "hello world" {
		t.Fatalf("unexpected streamed text: %q", got)
	}
}
