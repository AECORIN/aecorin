# Aecorin 01 — Unified LLM Client

A small, standard-library-only Go implementation of a provider-neutral LLM client for OpenAI Responses API, Anthropic Messages API, and Gemini Generate Content API.

## Scope

- `llm.Model`: one interface for synchronous and streamed generation.
- `llm.Registry`: concurrency-safe provider registration and lookup.
- OpenAI, Claude, and Gemini HTTP adapters.
- Shared request timeout and bounded retry behavior.
- SSE parsing for the three providers' different event formats.
- `httptest` protocol tests and optional real-API integration tests.

This first increment supports text messages. Tool calling, multimodal inputs, usage accounting, and provider routing belong to later Aecorin increments.

## Requirements

- Go 1.23 or later.
- No third-party Go modules are required.

## Test

```bash
gofmt -w .
go vet ./...
go test ./...
go test -race ./...
go build ./...
```

The tests use `httptest` and do not require API keys.

## Run a request

The example program reads environment variables directly; it does not load `.env` automatically and does not use a dotenv dependency. You can copy the template, edit it, and source it in your shell. Do not commit API keys.

```bash
cp .env.example .env
# Edit .env and fill in your API key, then load it into this shell.
set -a
source .env
set +a
go run ./cmd/example
```

Change `AECORIN_PROVIDER` to `claude` or `gemini` in `.env`, and set the corresponding key and model variables. Example model IDs are starting points only; verify access in your own provider account.

Run a streamed request:

```bash
go run ./cmd/example -stream
```

## Real API integration tests

These tests are opt-in through environment variables; missing credentials cause a test to be skipped.

```bash
export OPENAI_API_KEY="..."
export OPENAI_MODEL="<model-id-enabled-for-your-account>"
export ANTHROPIC_API_KEY="..."
export CLAUDE_MODEL="<model-id-enabled-for-your-account>"
export GEMINI_API_KEY="..."
export GEMINI_MODEL="<model-id-enabled-for-your-account>"
go test ./tests/integration -run TestRealAPI -v
```

Record the actual OS, architecture, Go version, provider, and model ID in test logs. Model availability, pricing, and account eligibility are controlled by each provider and can differ by account and region. Never log API keys. Network retries can duplicate a generation request if the provider processed it but the response was lost; production retry policies should account for billing and provider idempotency.

## Important retry behavior

- Non-streaming requests retry network failures and HTTP 408, 429, and 5xx responses, up to the configured attempt limit.
- `Retry-After` is honored, up to the configured maximum delay.
- Streaming requests retry only before any text has been emitted to the caller. Once a chunk is visible, a retry could duplicate output, so the client returns the error instead.
- Context cancellation and deadlines stop the operation and are not retried.

## Module layout

```text
.
├── cmd/example/main.go
├── pkg/llm/
│   ├── client.go
│   ├── registry.go
│   └── types.go
├── pkg/provider/
│   ├── openai/
│   ├── claude/
│   ├── gemini/
│   └── internal/
│       ├── httpx/
│       └── sse/
└── tests/integration/real_api_test.go
```

## License

No license has been selected yet. Do not redistribute this repository as an officially licensed Aecorin release until the project owner chooses and adds a license.

Author: AECORIN
