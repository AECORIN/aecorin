package llm

import (
	"context"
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
	Model     string    `json:"model"`
	System    string    `json:"system,omitempty"`
	Messages  []Message `json:"messages"`
	MaxTokens int       `json:"max_tokens,omitempty"`
}

// Response is the provider-neutral result returned by every Model implementation.
type Response struct {
	ID           string `json:"id,omitempty"`
	Model        string `json:"model,omitempty"`
	Content      string `json:"content"`
	FinishReason string `json:"finish_reason,omitempty"`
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
