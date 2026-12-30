package llm

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"
)

// RetryConfig controls bounded retries for retryable transport/provider failures.
type RetryConfig struct {
	MaxAttempts int
	BaseDelay   time.Duration
	MaxDelay    time.Duration
}

// ClientOptions controls the common timeout and retry behavior.
type ClientOptions struct {
	Timeout time.Duration
	Retry   RetryConfig
}

type Client struct {
	registry *Registry
	timeout  time.Duration
	retry    RetryConfig
}

func NewClient(registry *Registry, options ClientOptions) (*Client, error) {
	if registry == nil {
		return nil, errors.New("provider registry is required")
	}
	if options.Timeout <= 0 {
		options.Timeout = 60 * time.Second
	}
	if options.Retry.MaxAttempts <= 0 {
		options.Retry.MaxAttempts = 3
	}
	if options.Retry.BaseDelay <= 0 {
		options.Retry.BaseDelay = 200 * time.Millisecond
	}
	if options.Retry.MaxDelay <= 0 {
		options.Retry.MaxDelay = 2 * time.Second
	}
	if options.Retry.MaxDelay < options.Retry.BaseDelay {
		options.Retry.MaxDelay = options.Retry.BaseDelay
	}
	return &Client{registry: registry, timeout: options.Timeout, retry: options.Retry}, nil
}

func (c *Client) Generate(ctx context.Context, providerName string, req Request) (Response, error) {
	if err := req.Validate(); err != nil {
		return Response{}, err
	}
	model, err := c.registry.Get(providerName)
	if err != nil {
		return Response{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var lastErr error
	for attempt := 1; attempt <= c.retry.MaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return Response{}, err
		}
		response, callErr := model.Generate(ctx, req)
		if callErr == nil {
			return response, nil
		}
		lastErr = callErr
		if attempt == c.retry.MaxAttempts || !isRetryable(callErr) {
			break
		}
		if err := waitForRetry(ctx, retryDelay(c.retry, attempt, callErr)); err != nil {
			return Response{}, err
		}
	}
	return Response{}, fmt.Errorf("generate with provider %q: %w", providerName, lastErr)
}

func (c *Client) Stream(ctx context.Context, providerName string, req Request, onChunk func(Chunk) error) error {
	if err := req.Validate(); err != nil {
		return err
	}
	if onChunk == nil {
		return errors.New("stream callback is required")
	}
	model, err := c.registry.Get(providerName)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var lastErr error
	for attempt := 1; attempt <= c.retry.MaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		emittedText := false
		callErr := model.Stream(ctx, req, func(chunk Chunk) error {
			if chunk.Text != "" {
				emittedText = true
			}
			return onChunk(chunk)
		})
		if callErr == nil {
			return nil
		}
		lastErr = callErr
		// Once text is visible to the caller, replaying the whole stream can
		// duplicate user-visible content. Do not retry after the first text chunk.
		if emittedText || attempt == c.retry.MaxAttempts || !isRetryable(callErr) {
			break
		}
		if err := waitForRetry(ctx, retryDelay(c.retry, attempt, callErr)); err != nil {
			return err
		}
	}
	return fmt.Errorf("stream with provider %q: %w", providerName, lastErr)
}

type retryableError interface {
	Retryable() bool
}

type retryAfterError interface {
	RetryAfter() time.Duration
}

func isRetryable(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var classified retryableError
	if errors.As(err, &classified) {
		return classified.Retryable()
	}
	var networkErr net.Error
	return errors.As(err, &networkErr)
}

func retryDelay(config RetryConfig, attempt int, err error) time.Duration {
	var serverDelay retryAfterError
	if errors.As(err, &serverDelay) && serverDelay.RetryAfter() > 0 {
		if serverDelay.RetryAfter() > config.MaxDelay {
			return config.MaxDelay
		}
		return serverDelay.RetryAfter()
	}
	delay := config.BaseDelay
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay >= config.MaxDelay {
			return config.MaxDelay
		}
	}
	if delay > config.MaxDelay {
		return config.MaxDelay
	}
	return delay
}

func waitForRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
