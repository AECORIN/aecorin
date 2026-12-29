package claude

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aecorin/aecorin/pkg/llm"
)

func TestGenerateUsesMessagesProtocol(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Fatalf("unexpected Authorization: %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("anthropic-version") != apiVersion {
			t.Fatalf("unexpected anthropic-version: %q", r.Header.Get("anthropic-version"))
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["model"] != "test-model" || body["max_tokens"] != float64(90) || body["system"] != "be helpful" {
			t.Fatalf("unexpected request body: %#v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"type":"message","id":"msg_1","model":"test-model","content":[{"type":"text","text":"hello from Claude"}],"stop_reason":"end_turn"}`))
	}))
	defer server.Close()

	provider := New(Config{APIKey: "test-key", BaseURL: server.URL})
	response, err := provider.Generate(context.Background(), llm.Request{
		Model: "test-model", System: "be helpful", MaxTokens: 90,
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.Content != "hello from Claude" || response.ID != "msg_1" {
		t.Fatalf("unexpected response: %+v", response)
	}
}

func TestStreamParsesNamedSSEEvents(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"Claude \"}}\n\n"))
		_, _ = w.Write([]byte("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"stream\"}}\n\n"))
		_, _ = w.Write([]byte("event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"))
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
	if got != "Claude stream" {
		t.Fatalf("unexpected streamed text: %q", got)
	}
}
