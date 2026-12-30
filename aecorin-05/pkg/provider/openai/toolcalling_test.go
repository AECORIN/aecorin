package openai

import (
	"context"
	"encoding/json"
	"github.com/aecorin/aecorin/pkg/llm"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGenerateWithToolsProtocol(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		var body struct {
			Tools []map[string]any `json:"tools"`
			Input []map[string]any `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if len(body.Tools) != 1 || body.Tools[0]["name"] != "get_current_time" {
			t.Fatalf("tools=%#v", body.Tools)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_tool","model":"test","status":"completed","output":[{"type":"function_call","call_id":"call_1","name":"get_current_time","arguments":"{\"timezone\":\"Asia/Shanghai\"}"}]}`))
	}))
	defer server.Close()
	provider := New(Config{APIKey: "test", BaseURL: server.URL})
	response, err := provider.GenerateWithTools(context.Background(), llm.Request{Model: "test", Messages: []llm.Message{{Role: "user", Content: "现在几点"}}}, []llm.ToolDefinition{{Name: "get_current_time", Parameters: json.RawMessage(`{"type":"object","properties":{"timezone":{"type":"string"}},"required":["timezone"],"additionalProperties":false}`)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.ToolCalls) != 1 || response.ToolCalls[0].ID != "call_1" || response.ToolCalls[0].Name != "get_current_time" {
		t.Fatalf("response=%+v", response)
	}
}

func TestGenerateWithToolsSendsToolHistoryInOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input []map[string]any `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if len(body.Input) != 3 {
			t.Fatalf("input length=%d: %#v", len(body.Input), body.Input)
		}
		if body.Input[1]["type"] != "function_call" || body.Input[2]["type"] != "function_call_output" {
			t.Fatalf("tool exchange order invalid: %#v", body.Input)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_done","model":"test","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"done"}]}]}`))
	}))
	defer server.Close()
	provider := New(Config{APIKey: "test", BaseURL: server.URL})
	_, err := provider.GenerateWithTools(context.Background(), llm.Request{Model: "test", Messages: []llm.Message{{Role: "user", Content: "run"}}, ToolHistory: []llm.ToolExchange{{Call: llm.ToolCall{ID: "call_1", Name: "get_time", Arguments: `{}`}, Result: llm.ToolResult{CallID: "call_1", Name: "get_time", Output: `{"time":"12:00"}`}}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
}
