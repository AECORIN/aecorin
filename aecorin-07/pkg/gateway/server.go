package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aecorin/aecorin/pkg/llm"
	"github.com/aecorin/aecorin/pkg/router"
)

// Server exposes an OpenAI Chat Completions-compatible HTTP API.
type Server struct {
	providers *ProviderRegistry
	models    *ModelRegistry
	config    Config
	router    *router.Router
}

func NewServer(providers *ProviderRegistry, models *ModelRegistry, config Config) (*Server, error) {
	if providers == nil || models == nil {
		return nil, errors.New("provider and model registries are required")
	}
	if config.RequestTimeout <= 0 {
		config.RequestTimeout = 90 * time.Second
	}
	if config.MaxBodyBytes <= 0 {
		config.MaxBodyBytes = 1 << 20
	}
	return &Server{providers: providers, models: models, config: config}, nil
}

// SetRouter enables model="auto" requests. Named model aliases keep their existing behavior.
func (s *Server) SetRouter(modelRouter *router.Router) {
	s.router = modelRouter
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /v1/models", s.handleModels)
	mux.HandleFunc("GET /v1/router/status", s.handleRouterStatus)
	mux.HandleFunc("POST /v1/chat/completions", s.handleChatCompletions)
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleRouterStatus(w http.ResponseWriter, _ *http.Request) {
	if s.router == nil {
		writeAPIError(w, http.StatusNotFound, "invalid_request_error", "model router is not configured", "router_unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": s.router.Status()})
}

func (s *Server) handleModels(w http.ResponseWriter, _ *http.Request) {
	type modelItem struct {
		ID     string `json:"id"`
		Object string `json:"object"`
	}
	items := make([]modelItem, 0)
	for _, alias := range s.models.Aliases() {
		items = append(items, modelItem{ID: alias, Object: "model"})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": items})
}

func (s *Server) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.config.MaxBodyBytes)
	defer r.Body.Close()
	var input chatCompletionRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&input); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request_error", "invalid JSON request", "invalid_json")
		return
	}
	if err := ensureEOF(decoder); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request_error", "request must contain one JSON object", "invalid_json")
		return
	}
	req, _, provider, err := s.prepare(input)
	if err != nil {
		status, kind, code := classifyPrepareError(err)
		writeAPIError(w, status, kind, err.Error(), code)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.config.RequestTimeout)
	defer cancel()
	if provider == nil {
		if s.router == nil {
			writeAPIError(w, http.StatusNotFound, "invalid_request_error", "automatic model routing is not configured", "router_unavailable")
			return
		}
		requirements := router.Requirements{Task: input.Task, Strategy: router.Strategy(input.Strategy), Streaming: input.Stream}
		if input.Stream {
			s.streamRouted(w, ctx, input.Model, req, requirements)
			return
		}
		response, _, routeErr := s.router.Generate(ctx, req, requirements)
		if routeErr != nil {
			status, kind, code := classifyUpstreamError(routeErr)
			writeAPIError(w, status, kind, "all routed model requests failed: "+routeErr.Error(), code)
			return
		}
		finish := normalizeFinishReason(response.FinishReason)
		writeJSON(w, http.StatusOK, chatCompletionResponse{
			ID: response.ID, Object: "chat.completion", Created: time.Now().Unix(), Model: input.Model,
			Choices: []chatCompletionChoice{{Index: 0, Message: &chatMessage{Role: "assistant", Content: response.Content}, FinishReason: &finish}},
		})
		return
	}
	if input.Stream {
		s.stream(w, ctx, provider, input.Model, req)
		return
	}
	response, err := provider.Generate(ctx, req)
	if err != nil {
		status, kind, code := classifyUpstreamError(err)
		writeAPIError(w, status, kind, "upstream provider request failed: "+err.Error(), code)
		return
	}
	finish := normalizeFinishReason(response.FinishReason)
	writeJSON(w, http.StatusOK, chatCompletionResponse{
		ID: response.ID, Object: "chat.completion", Created: time.Now().Unix(), Model: input.Model,
		Choices: []chatCompletionChoice{{Index: 0, Message: &chatMessage{Role: "assistant", Content: response.Content}, FinishReason: &finish}},
	})
}

func (s *Server) prepare(input chatCompletionRequest) (llm.Request, ModelRoute, llm.Model, error) {
	if input.Temperature != nil || input.TopP != nil {
		return llm.Request{}, ModelRoute{}, nil, errors.New("temperature and top_p are not supported by this gateway version")
	}
	if input.MaxTokens < 0 {
		return llm.Request{}, ModelRoute{}, nil, errors.New("max_tokens cannot be negative")
	}
	if strings.TrimSpace(input.Model) == "" {
		return llm.Request{}, ModelRoute{}, nil, errors.New("model is required")
	}
	if len(input.Messages) == 0 {
		return llm.Request{}, ModelRoute{}, nil, errors.New("messages must not be empty")
	}
	var system string
	messages := make([]llm.Message, 0, len(input.Messages))
	for i, message := range input.Messages {
		if strings.TrimSpace(message.Content) == "" {
			return llm.Request{}, ModelRoute{}, nil, fmt.Errorf("messages[%d].content is required", i)
		}
		switch message.Role {
		case "system":
			if system != "" {
				return llm.Request{}, ModelRoute{}, nil, errors.New("only one system message is supported")
			}
			system = message.Content
		case "user", "assistant":
			messages = append(messages, llm.Message{Role: message.Role, Content: message.Content})
		default:
			return llm.Request{}, ModelRoute{}, nil, fmt.Errorf("unsupported message role %q; supported roles: system, user, assistant", message.Role)
		}
	}
	if len(messages) == 0 {
		return llm.Request{}, ModelRoute{}, nil, errors.New("at least one user or assistant message is required")
	}
	req := llm.Request{Model: input.Model, System: system, Messages: messages, MaxTokens: input.MaxTokens}
	if err := req.Validate(); err != nil {
		return llm.Request{}, ModelRoute{}, nil, err
	}
	if strings.EqualFold(strings.TrimSpace(input.Model), "auto") {
		if s.router == nil {
			return llm.Request{}, ModelRoute{}, nil, errors.New("automatic model routing is not configured")
		}
		return req, ModelRoute{}, nil, nil
	}
	route, err := s.models.Resolve(input.Model)
	if err != nil {
		return llm.Request{}, ModelRoute{}, nil, err
	}
	provider, err := s.providers.Get(route.Provider)
	if err != nil {
		return llm.Request{}, ModelRoute{}, nil, err
	}
	req.Model = route.Model
	return req, route, provider, nil
}

func (s *Server) stream(w http.ResponseWriter, ctx context.Context, provider llm.Model, publicModel string, req llm.Request) {
	s.streamWith(w, ctx, publicModel, req, func(ctx context.Context, req llm.Request, onChunk func(llm.Chunk) error) error {
		return provider.Stream(ctx, req, onChunk)
	})
}

func (s *Server) streamRouted(w http.ResponseWriter, ctx context.Context, publicModel string, req llm.Request, requirements router.Requirements) {
	s.streamWith(w, ctx, publicModel, req, func(ctx context.Context, req llm.Request, onChunk func(llm.Chunk) error) error {
		_, err := s.router.Stream(ctx, req, requirements, onChunk)
		return err
	})
}

func (s *Server) streamWith(w http.ResponseWriter, ctx context.Context, publicModel string, req llm.Request, run func(context.Context, llm.Request, func(llm.Chunk) error) error) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeAPIError(w, http.StatusInternalServerError, "server_error", "streaming is not supported by this server", "stream_unsupported")
		return
	}
	id := newCompletionID()
	created := time.Now().Unix()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	writeEvent := func(value any) error {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}
	if err := writeEvent(chatCompletionResponse{
		ID: id, Object: "chat.completion.chunk", Created: created, Model: publicModel,
		Choices: []chatCompletionChoice{{Index: 0, Delta: &chatMessage{Role: "assistant"}}},
	}); err != nil {
		return
	}
	streamErr := run(ctx, req, func(chunk llm.Chunk) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return writeEvent(chatCompletionResponse{
			ID: id, Object: "chat.completion.chunk", Created: created, Model: publicModel,
			Choices: []chatCompletionChoice{{Index: 0, Delta: &chatMessage{Content: chunk.Text}}},
		})
	})
	if streamErr != nil {
		if ctx.Err() == nil {
			_ = writeEvent(apiError{Error: apiErrorBody{Message: "upstream provider stream failed: " + streamErr.Error(), Type: "server_error", Code: "upstream_error"}})
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
		return
	}
	finish := "stop"
	_ = writeEvent(chatCompletionResponse{
		ID: id, Object: "chat.completion.chunk", Created: created, Model: publicModel,
		Choices: []chatCompletionChoice{{Index: 0, Delta: &chatMessage{}, FinishReason: &finish}},
	})
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
	flusher.Flush()
}

func ensureEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func classifyPrepareError(err error) (int, string, string) {
	switch {
	case errors.Is(err, ErrModelNotFound):
		return http.StatusNotFound, "invalid_request_error", "model_not_found"
	case errors.Is(err, ErrProviderNotFound):
		return http.StatusBadGateway, "server_error", "provider_not_found"
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "server_error", "upstream_timeout"
	case errors.Is(err, context.Canceled):
		return 499, "server_error", "request_cancelled"
	default:
		return http.StatusBadRequest, "invalid_request_error", "invalid_request"
	}
}

func classifyUpstreamError(err error) (int, string, string) {
	if errors.Is(err, router.ErrUnknownStrategy) {
		return http.StatusBadRequest, "invalid_request_error", "invalid_routing_strategy"
	}
	if errors.Is(err, router.ErrNoCandidate) {
		return http.StatusServiceUnavailable, "server_error", "no_compatible_model"
	}
	if errors.Is(err, router.ErrNoHealthyModel) {
		return http.StatusServiceUnavailable, "server_error", "no_healthy_model"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return http.StatusGatewayTimeout, "server_error", "upstream_timeout"
	}
	if errors.Is(err, context.Canceled) {
		return 499, "server_error", "request_cancelled"
	}
	return http.StatusBadGateway, "server_error", "upstream_error"
}

func normalizeFinishReason(reason string) string {
	switch strings.ToLower(reason) {
	case "", "completed", "stop", "end_turn", "stop_sequence":
		return "stop"
	case "length", "max_tokens", "incomplete":
		return "length"
	default:
		return "stop"
	}
}

func newCompletionID() string {
	var data [12]byte
	if _, err := rand.Read(data[:]); err != nil {
		return fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano())
	}
	return "chatcmpl-" + hex.EncodeToString(data[:])
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeAPIError(w http.ResponseWriter, status int, kind, message, code string) {
	writeJSON(w, status, apiError{Error: apiErrorBody{Message: message, Type: kind, Code: code}})
}
