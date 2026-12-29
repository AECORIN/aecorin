package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/aecorin/aecorin/pkg/llm"
	"github.com/aecorin/aecorin/pkg/provider/internal/httpx"
	"github.com/aecorin/aecorin/pkg/provider/internal/sse"
)

const (
	defaultBaseURL = "https://api.anthropic.com"
	apiVersion     = "2026-10-21"
)

type Config struct {
	APIKey     string
	BaseURL    string
	HTTPClient *http.Client
}

type Provider struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

func New(config Config) *Provider {
	baseURL := config.BaseURL
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	client := config.HTTPClient
	if client == nil {
		client = &http.Client{}
	}
	return &Provider{apiKey: config.APIKey, baseURL: strings.TrimRight(baseURL, "/"), client: client}
}

type requestBody struct {
	Model     string    `json:"model"`
	MaxTokens int       `json:"max_tokens"`
	System    string    `json:"system,omitempty"`
	Messages  []message `json:"messages"`
	Stream    bool      `json:"stream,omitempty"`
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func makeRequest(req llm.Request, stream bool) requestBody {
	messages := make([]message, 0, len(req.Messages))
	for _, item := range req.Messages {
		messages = append(messages, message{Role: item.Role, Content: item.Content})
	}
	return requestBody{
		Model:     req.Model,
		MaxTokens: req.OutputTokenLimit(),
		System:    req.System,
		Messages:  messages,
		Stream:    stream,
	}
}

func (p *Provider) headers() map[string]string {
	return map[string]string{
		"Authorization":     "Bearer " + p.apiKey,
		"anthropic-version": apiVersion,
	}
}

func (p *Provider) Generate(ctx context.Context, req llm.Request) (llm.Response, error) {
	if strings.TrimSpace(p.apiKey) == "" {
		return llm.Response{}, errors.New("Claude API key is required")
	}
	if err := req.Validate(); err != nil {
		return llm.Response{}, err
	}
	response, err := httpx.DoJSON(ctx, p.client, httpx.Endpoint(p.baseURL, "/v1/messages"), p.headers(), makeRequest(req, false), false)
	if err != nil {
		return llm.Response{}, err
	}
	defer response.Body.Close()

	var result responseBody
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return llm.Response{}, fmt.Errorf("decode Claude response: %w", err)
	}
	if result.Type == "error" {
		return llm.Response{}, fmt.Errorf("Claude API error: %s", result.Error.Message)
	}
	var content strings.Builder
	for _, block := range result.Content {
		if block.Type == "text" {
			content.WriteString(block.Text)
		}
	}
	return llm.Response{
		ID:           result.ID,
		Model:        result.Model,
		Content:      content.String(),
		FinishReason: result.StopReason,
	}, nil
}

type responseBody struct {
	Type       string `json:"type"`
	ID         string `json:"id"`
	Model      string `json:"model"`
	StopReason string `json:"stop_reason"`
	Content    []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (p *Provider) Stream(ctx context.Context, req llm.Request, onChunk func(llm.Chunk) error) error {
	if strings.TrimSpace(p.apiKey) == "" {
		return errors.New("Claude API key is required")
	}
	if err := req.Validate(); err != nil {
		return err
	}
	if onChunk == nil {
		return errors.New("stream callback is required")
	}
	response, err := httpx.DoJSON(ctx, p.client, httpx.Endpoint(p.baseURL, "/v1/messages"), p.headers(), makeRequest(req, true), true)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	completed := false
	returnErr := sse.Read(response.Body, func(event sse.Event) error {
		var payload struct {
			Type  string `json:"type"`
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal([]byte(event.Data), &payload); err != nil {
			return fmt.Errorf("decode Claude SSE event: %w", err)
		}
		eventType := payload.Type
		if eventType == "" {
			eventType = event.Name
		}
		switch eventType {
		case "content_block_delta":
			if payload.Delta.Type == "text_delta" && payload.Delta.Text != "" {
				return onChunk(llm.Chunk{Text: payload.Delta.Text})
			}
		case "message_stop":
			completed = true
		case "error":
			if payload.Error.Message != "" {
				return fmt.Errorf("Claude stream error: %s", payload.Error.Message)
			}
			return fmt.Errorf("Claude stream error: %s", payload.Message)
		}
		return nil
	})
	if returnErr != nil {
		return returnErr
	}
	if !completed {
		return errors.New("Claude stream ended before message_stop")
	}
	return nil
}
