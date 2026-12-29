package llm

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeModel struct {
	generate func(context.Context, Request) (Response, error)
	stream   func(context.Context, Request, func(Chunk) error) error
}

func (f fakeModel) Generate(ctx context.Context, req Request) (Response, error) {
	return f.generate(ctx, req)
}

func (f fakeModel) Stream(ctx context.Context, req Request, callback func(Chunk) error) error {
	return f.stream(ctx, req, callback)
}

type temporaryError struct{}

func (temporaryError) Error() string   { return "temporary" }
func (temporaryError) Retryable() bool { return true }

func testRequest() Request {
	return Request{Model: "test-model", Messages: []Message{{Role: "user", Content: "hello"}}}
}

func TestRegistryRegisterGetAndNames(t *testing.T) {
	registry := NewRegistry()
	model := fakeModel{}
	if err := registry.Register(" OpenAI ", model); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Get("openai"); err != nil {
		t.Fatal(err)
	}
	if got := registry.Names(); len(got) != 1 || got[0] != "openai" {
		t.Fatalf("unexpected names: %#v", got)
	}
	if err := registry.Register("openai", model); err == nil {
		t.Fatal("expected duplicate registration error")
	}
}

func TestClientGenerateRetriesTemporaryFailure(t *testing.T) {
	calls := 0
	registry := NewRegistry()
	_ = registry.Register("fake", fakeModel{generate: func(context.Context, Request) (Response, error) {
		calls++
		if calls == 1 {
			return Response{}, temporaryError{}
		}
		return Response{Content: "ok"}, nil
	}, stream: func(context.Context, Request, func(Chunk) error) error { return nil }})
	client, err := NewClient(registry, ClientOptions{Retry: RetryConfig{MaxAttempts: 2, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Generate(context.Background(), "fake", testRequest())
	if err != nil {
		t.Fatal(err)
	}
	if response.Content != "ok" || calls != 2 {
		t.Fatalf("response=%+v calls=%d", response, calls)
	}
}

func TestClientStreamDoesNotRetryAfterVisibleText(t *testing.T) {
	calls := 0
	registry := NewRegistry()
	_ = registry.Register("fake", fakeModel{generate: func(context.Context, Request) (Response, error) {
		return Response{}, nil
	}, stream: func(_ context.Context, _ Request, callback func(Chunk) error) error {
		calls++
		if err := callback(Chunk{Text: "partial"}); err != nil {
			return err
		}
		return temporaryError{}
	}})
	client, err := NewClient(registry, ClientOptions{Retry: RetryConfig{MaxAttempts: 3, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	var text string
	err = client.Stream(context.Background(), "fake", testRequest(), func(chunk Chunk) error {
		text += chunk.Text
		return nil
	})
	if err == nil {
		t.Fatal("expected stream error")
	}
	if calls != 1 || text != "partial" {
		t.Fatalf("calls=%d text=%q", calls, text)
	}
}

func TestClientTimeout(t *testing.T) {
	registry := NewRegistry()
	_ = registry.Register("fake", fakeModel{generate: func(ctx context.Context, _ Request) (Response, error) {
		<-ctx.Done()
		return Response{}, ctx.Err()
	}, stream: func(context.Context, Request, func(Chunk) error) error { return nil }})
	client, err := NewClient(registry, ClientOptions{Timeout: 10 * time.Millisecond, Retry: RetryConfig{MaxAttempts: 1}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Generate(context.Background(), "fake", testRequest())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}
}

func TestRequestValidation(t *testing.T) {
	cases := []struct {
		name string
		req  Request
	}{
		{name: "model required", req: Request{Messages: []Message{{Role: "user", Content: "hello"}}}},
		{name: "message required", req: Request{Model: "test"}},
		{name: "role invalid", req: Request{Model: "test", Messages: []Message{{Role: "system", Content: "no"}}}},
		{name: "content required", req: Request{Model: "test", Messages: []Message{{Role: "user"}}}},
		{name: "negative tokens", req: Request{Model: "test", MaxTokens: -1, Messages: []Message{{Role: "user", Content: "hello"}}}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if err := test.req.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}
