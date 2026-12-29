package openai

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

const defaultBaseURL = "https://api.openai.com"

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
	Model           string         `json:"model"`
	Instructions    string         `json:"instructions,omitempty"`
	Input           []inputMessage `json:"input"`
	MaxOutputTokens int            `json:"max_output_tokens,omitempty"`
	Stream          bool           `json:"stream,omitempty"`
}

type inputMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func makeRequest(req llm.Request, stream bool) requestBody {
	messages := make([]inputMessage, 0, len(req.Messages))
	for _, message := range req.Messages {
		messages = append(messages, inputMessage{Role: message.Role, Content: message.Content})
	}
	return requestBody{
		Model:           req.Model,
		Instructions:    req.System,
		Input:           messages,
		MaxOutputTokens: req.OutputTokenLimit(),
		Stream:          stream,
	}
}

func (p *Provider) headers() map[string]string {
	return map[string]string{"Authorization": "Bearer " + p.apiKey}
}

func (p *Provider) Generate(ctx context.Context, req llm.Request) (llm.Response, error) {
	if strings.TrimSpace(p.apiKey) == "" {
		return llm.Response{}, errors.New("OpenAI API key is required")
	}
	if err := req.Validate(); err != nil {
		return llm.Response{}, err
	}
	response, err := httpx.DoJSON(ctx, p.client, httpx.Endpoint(p.baseURL, "/v1/responses"), p.headers(), makeRequest(req, false), false)
	if err != nil {
		return llm.Response{}, err
	}
	defer response.Body.Close()

	var result responseBody
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return llm.Response{}, fmt.Errorf("decode OpenAI response: %w", err)
	}
	if result.Error != nil {
		return llm.Response{}, fmt.Errorf("OpenAI API error: %s", result.Error.Message)
	}
	if result.Status == "failed" || result.Status == "incomplete" {
		return llm.Response{}, fmt.Errorf("OpenAI response finished with status %q", result.Status)
	}

	var content strings.Builder
	for _, item := range result.Output {
		for _, part := range item.Content {
			if part.Type == "output_text" {
				content.WriteString(part.Text)
			}
		}
	}
	return llm.Response{
		ID:           result.ID,
		Model:        result.Model,
		Content:      content.String(),
		FinishReason: result.Status,
	}, nil
}

type responseBody struct {
	ID     string `json:"id"`
	Model  string `json:"model"`
	Status string `json:"status"`
	Output []struct {
		Type    string `json:"type"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"output"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (p *Provider) Stream(ctx context.Context, req llm.Request, onChunk func(llm.Chunk) error) error {
	if strings.TrimSpace(p.apiKey) == "" {
		return errors.New("OpenAI API key is required")
	}
	if err := req.Validate(); err != nil {
		return err
	}
	if onChunk == nil {
		return errors.New("stream callback is required")
	}
	response, err := httpx.DoJSON(ctx, p.client, httpx.Endpoint(p.baseURL, "/v1/responses"), p.headers(), makeRequest(req, true), true)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	completed := false
	returnErr := sse.Read(response.Body, func(event sse.Event) error {
		var payload struct {
			Type     string `json:"type"`
			Delta    string `json:"delta"`
			Message  string `json:"message"`
			Response struct {
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"response"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(event.Data), &payload); err != nil {
			return fmt.Errorf("decode OpenAI SSE event: %w", err)
		}
		eventType := payload.Type
		if eventType == "" {
			eventType = event.Name
		}
		switch eventType {
		case "response.output_text.delta":
			if payload.Delta != "" {
				return onChunk(llm.Chunk{Text: payload.Delta})
			}
		case "response.completed":
			completed = true
		case "response.failed", "response.incomplete", "error":
			if payload.Error != nil {
				return fmt.Errorf("OpenAI stream error: %s", payload.Error.Message)
			}
			if payload.Response.Error != nil {
				return fmt.Errorf("OpenAI stream error: %s", payload.Response.Error.Message)
			}
			if payload.Message != "" {
				return fmt.Errorf("OpenAI stream error: %s", payload.Message)
			}
			return fmt.Errorf("OpenAI stream ended with event %q", eventType)
		}
		return nil
	})
	if returnErr != nil {
		return returnErr
	}
	if !completed {
		return errors.New("OpenAI stream ended before response.completed")
	}
	return nil
}
