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
	Input           []any          `json:"input"`
	Tools           []functionTool `json:"tools,omitempty"`
	ToolChoice      string         `json:"tool_choice,omitempty"`
	MaxOutputTokens int            `json:"max_output_tokens,omitempty"`
	Stream          bool           `json:"stream,omitempty"`
}

type inputMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
type functionTool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}
type functionCallInput struct {
	Type      string `json:"type"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}
type functionOutputInput struct {
	Type   string `json:"type"`
	CallID string `json:"call_id"`
	Output string `json:"output"`
}

func makeRequest(req llm.Request, stream bool) requestBody {
	messages := make([]any, 0, len(req.Messages)+len(req.ToolHistory))
	for _, message := range req.Messages {
		messages = append(messages, inputMessage{Role: message.Role, Content: message.Content})
	}
	for _, exchange := range req.ToolHistory {
		if len(exchange.Call.RawItem) > 0 {
			messages = append(messages, json.RawMessage(exchange.Call.RawItem))
		} else {
			messages = append(messages, functionCallInput{Type: "function_call", CallID: exchange.Call.ID, Name: exchange.Call.Name, Arguments: exchange.Call.Arguments})
		}
		messages = append(messages, functionOutputInput{Type: "function_call_output", CallID: exchange.Result.CallID, Output: exchange.Result.Output})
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
	var calls []llm.ToolCall
	for _, rawItem := range result.Output {
		var item struct {
			Type      string `json:"type"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			Content   []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if err := json.Unmarshal(rawItem, &item); err != nil {
			return llm.Response{}, fmt.Errorf("decode OpenAI output item: %w", err)
		}
		if item.Type == "function_call" {
			calls = append(calls, llm.ToolCall{ID: item.CallID, Name: item.Name, Arguments: item.Arguments, RawItem: append(json.RawMessage(nil), rawItem...)})
			continue
		}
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
		ToolCalls:    calls,
	}, nil
}

type responseBody struct {
	ID     string            `json:"id"`
	Model  string            `json:"model"`
	Status string            `json:"status"`
	Output []json.RawMessage `json:"output"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// GenerateWithTools advertises application-owned functions and returns calls for the Agent Loop.
func (p *Provider) GenerateWithTools(ctx context.Context, req llm.Request, tools []llm.ToolDefinition) (llm.Response, error) {
	if strings.TrimSpace(p.apiKey) == "" {
		return llm.Response{}, errors.New("OpenAI API key is required")
	}
	if err := req.Validate(); err != nil {
		return llm.Response{}, err
	}
	body := makeRequest(req, false)
	for _, tool := range tools {
		body.Tools = append(body.Tools, functionTool{Type: "function", Name: tool.Name, Description: tool.Description, Parameters: tool.Parameters})
	}
	if len(body.Tools) > 0 {
		body.ToolChoice = "auto"
	}
	response, err := httpx.DoJSON(ctx, p.client, httpx.Endpoint(p.baseURL, "/v1/responses"), p.headers(), body, false)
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
	var calls []llm.ToolCall
	for _, rawItem := range result.Output {
		var item struct {
			Type      string `json:"type"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			Content   []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if err := json.Unmarshal(rawItem, &item); err != nil {
			return llm.Response{}, fmt.Errorf("decode OpenAI output item: %w", err)
		}
		if item.Type == "function_call" {
			calls = append(calls, llm.ToolCall{ID: item.CallID, Name: item.Name, Arguments: item.Arguments, RawItem: append(json.RawMessage(nil), rawItem...)})
			continue
		}
		for _, part := range item.Content {
			if part.Type == "output_text" {
				content.WriteString(part.Text)
			}
		}
	}
	return llm.Response{ID: result.ID, Model: result.Model, Content: content.String(), FinishReason: result.Status, ToolCalls: calls}, nil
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
