package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Message is a text message exchanged with a model.
// Tool messages and multimodal content are intentionally left for later stages.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Request is the provider-neutral input accepted by every Model implementation.
type Request struct {
	Model       string         `json:"model"`
	System      string         `json:"system,omitempty"`
	Messages    []Message      `json:"messages"`
	MaxTokens   int            `json:"max_tokens,omitempty"`
	ToolCalls   []ToolCall     `json:"tool_calls,omitempty"`
	ToolResults []ToolResult   `json:"tool_results,omitempty"`
	ToolHistory []ToolExchange `json:"tool_history,omitempty"`
}

// Response is the provider-neutral result returned by every Model implementation.
type Response struct {
	ID           string     `json:"id,omitempty"`
	Model        string     `json:"model,omitempty"`
	Content      string     `json:"content"`
	FinishReason string     `json:"finish_reason,omitempty"`
	ToolCalls    []ToolCall `json:"tool_calls,omitempty"`
}

// Chunk contains one incremental text fragment from a streamed response.
type Chunk struct {
	Text string `json:"text"`
}

// Model hides the wire protocol of an LLM provider.
// Implementations must honor ctx cancellation and must close response bodies.
type Model interface {
	Generate(ctx context.Context, req Request) (Response, error)
	Stream(ctx context.Context, req Request, onChunk func(Chunk) error) error
}

func (r Request) Validate() error {
	if strings.TrimSpace(r.Model) == "" {
		return errors.New("model name is required")
	}
	if len(r.Messages) == 0 {
		return errors.New("at least one message is required")
	}
	for i, message := range r.Messages {
		if message.Role != "user" && message.Role != "assistant" {
			return fmt.Errorf("messages[%d].role must be user or assistant", i)
		}
		if strings.TrimSpace(message.Content) == "" {
			return fmt.Errorf("messages[%d].content is required", i)
		}
	}
	if r.MaxTokens < 0 {
		return errors.New("max_tokens cannot be negative")
	}
	return nil
}

func (r Request) OutputTokenLimit() int {
	if r.MaxTokens > 0 {
		return r.MaxTokens
	}
	return 1024
}

// ToolDefinition describes a function that a model may request the application to run.
type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ToolCall is a model-generated request. It is not executed until the application validates it.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"`
	RawItem   json.RawMessage `json:"-"`
}

// ToolExchange preserves call/result ordering across multiple Agent Loop turns.
type ToolExchange struct {
	Call   ToolCall   `json:"call"`
	Result ToolResult `json:"result"`
}

// ToolResult links an application-produced result to a model-generated call.
type ToolResult struct {
	CallID  string `json:"call_id"`
	Name    string `json:"name"`
	Output  string `json:"output"`
	IsError bool   `json:"is_error,omitempty"`
}

// ToolModel is an optional capability implemented by providers that support function calling.
type ToolModel interface {
	GenerateWithTools(ctx context.Context, req Request, tools []ToolDefinition) (Response, error)
}
