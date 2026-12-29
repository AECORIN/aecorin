package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/aecorin/aecorin/pkg/llm"
	"github.com/aecorin/aecorin/pkg/provider/internal/httpx"
	"github.com/aecorin/aecorin/pkg/provider/internal/sse"
)

const defaultBaseURL = "https://generativelanguage.googleapis.com"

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
	SystemInstruction *systemInstruction `json:"systemInstruction,omitempty"`
	Contents          []content          `json:"contents"`
	GenerationConfig  generationConfig   `json:"generationConfig"`
}

type systemInstruction struct {
	Parts []part `json:"parts"`
}

type content struct {
	Role  string `json:"role"`
	Parts []part `json:"parts"`
}

type part struct {
	Text string `json:"text"`
}

type generationConfig struct {
	MaxOutputTokens int `json:"maxOutputTokens"`
}

func makeRequest(req llm.Request) requestBody {
	contents := make([]content, 0, len(req.Messages))
	for _, message := range req.Messages {
		role := message.Role
		if role == "assistant" {
			role = "model"
		}
		contents = append(contents, content{Role: role, Parts: []part{{Text: message.Content}}})
	}
	body := requestBody{
		Contents:         contents,
		GenerationConfig: generationConfig{MaxOutputTokens: req.OutputTokenLimit()},
	}
	if req.System != "" {
		body.SystemInstruction = &systemInstruction{Parts: []part{{Text: req.System}}}
	}
	return body
}

func (p *Provider) headers() map[string]string {
	return map[string]string{"x-goog-api-key": p.apiKey}
}

func (p *Provider) endpoint(model, method string, stream bool) string {
	path := "/v1beta/models/" + url.PathEscape(model) + ":" + method
	endpoint := httpx.Endpoint(p.baseURL, path)
	if stream {
		return endpoint + "?alt=sse"
	}
	return endpoint
}

func (p *Provider) Generate(ctx context.Context, req llm.Request) (llm.Response, error) {
	if strings.TrimSpace(p.apiKey) == "" {
		return llm.Response{}, errors.New("Gemini API key is required")
	}
	if err := req.Validate(); err != nil {
		return llm.Response{}, err
	}
	response, err := httpx.DoJSON(ctx, p.client, p.endpoint(req.Model, "generateContent", false), p.headers(), makeRequest(req), false)
	if err != nil {
		return llm.Response{}, err
	}
	defer response.Body.Close()

	var result responseBody
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return llm.Response{}, fmt.Errorf("decode Gemini response: %w", err)
	}
	if result.Error != nil {
		return llm.Response{}, fmt.Errorf("Gemini API error: %s", result.Error.Message)
	}
	if result.PromptFeedback.BlockReason != "" {
		return llm.Response{}, fmt.Errorf("Gemini blocked the prompt: %s", result.PromptFeedback.BlockReason)
	}
	content, finishReason := extractText(result.Candidates)
	return llm.Response{
		ID:           result.ResponseID,
		Model:        result.ModelVersion,
		Content:      content,
		FinishReason: finishReason,
	}, nil
}

type responseBody struct {
	ResponseID   string `json:"responseId"`
	ModelVersion string `json:"modelVersion"`
	Candidates   []struct {
		Content struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func extractText(candidates []struct {
	Content struct {
		Parts []struct {
			Text string `json:"text"`
		} `json:"parts"`
	} `json:"content"`
	FinishReason string `json:"finishReason"`
}) (string, string) {
	var text strings.Builder
	finishReason := ""
	for _, candidate := range candidates {
		for _, item := range candidate.Content.Parts {
			text.WriteString(item.Text)
		}
		if finishReason == "" {
			finishReason = candidate.FinishReason
		}
	}
	return text.String(), finishReason
}

func (p *Provider) Stream(ctx context.Context, req llm.Request, onChunk func(llm.Chunk) error) error {
	if strings.TrimSpace(p.apiKey) == "" {
		return errors.New("Gemini API key is required")
	}
	if err := req.Validate(); err != nil {
		return err
	}
	if onChunk == nil {
		return errors.New("stream callback is required")
	}
	response, err := httpx.DoJSON(ctx, p.client, p.endpoint(req.Model, "streamGenerateContent", true), p.headers(), makeRequest(req), true)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	receivedEvent := false
	completed := false
	err = sse.Read(response.Body, func(event sse.Event) error {
		if event.Data == "" {
			return nil
		}
		receivedEvent = true
		var payload responseBody
		if err := json.Unmarshal([]byte(event.Data), &payload); err != nil {
			return fmt.Errorf("decode Gemini SSE event: %w", err)
		}
		if payload.Error != nil {
			return fmt.Errorf("Gemini stream error: %s", payload.Error.Message)
		}
		if payload.PromptFeedback.BlockReason != "" {
			return fmt.Errorf("Gemini blocked the prompt: %s", payload.PromptFeedback.BlockReason)
		}
		text, finishReason := extractText(payload.Candidates)
		if finishReason != "" {
			completed = true
		}
		if text != "" {
			return onChunk(llm.Chunk{Text: text})
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !receivedEvent {
		return errors.New("Gemini stream ended without response events")
	}
	if !completed {
		return errors.New("Gemini stream ended before a candidate finish reason")
	}
	return nil
}
