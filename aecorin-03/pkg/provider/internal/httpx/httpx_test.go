package httpx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDoJSONClassifiesRetryableStatusAndRetryAfter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"slow down"}`))
	}))
	defer server.Close()

	_, err := DoJSON(context.Background(), server.Client(), server.URL, nil, map[string]string{"hello": "world"}, false)
	if err == nil {
		t.Fatal("expected HTTP error")
	}
	var providerErr *HTTPError
	if !errors.As(err, &providerErr) {
		t.Fatalf("expected HTTPError, got %T", err)
	}
	if !providerErr.Retryable() || providerErr.RetryAfter() != 2*time.Second {
		t.Fatalf("unexpected retry metadata: %+v", providerErr)
	}
}

func TestDoJSONDoesNotRetryClientErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`invalid`))
	}))
	defer server.Close()
	_, err := DoJSON(context.Background(), server.Client(), server.URL, nil, nil, false)
	var providerErr *HTTPError
	if !errors.As(err, &providerErr) || providerErr.Retryable() {
		t.Fatalf("expected non-retryable HTTP 400, got %v", err)
	}
}
