# Aecorin — Article 02 Tool Calling

Author: AECORIN  
Project: Open Source AI Agent Platform Built with Go

This source snapshot continues Article 01 in the same Go module (`github.com/aecorin/aecorin`). It adds:

- `pkg/tools`: Tool Registry, bounded JSON Schema subset validation, Tool Executor.
- `pkg/agent`: bounded Agent Loop.
- `pkg/llm`: optional `ToolModel` interface and normalized tool-call/result types.
- `pkg/provider/openai`: OpenAI Responses API function-calling adapter.
- `examples/toolcalling`: `get_current_time` and `calculate` tools.
- `cmd/toolcalling`: real-model command-line example.

The Claude and Gemini adapters from Article 01 remain text-only in this snapshot. Tool Calling is implemented against OpenAI Responses API in this increment; other providers can add their own protocol adapters behind `llm.ToolModel`.

## Requirements

Go 1.23 or later. No third-party Go modules.

## Run tests and checks

```bash
gofmt -w .
go vet ./...
go test ./...
go test -race ./...
go build ./...
```

## Run with a real OpenAI model

```bash
export OPENAI_API_KEY="your-api-key"
export OPENAI_MODEL="model-id-enabled-for-your-account"
go run ./cmd/toolcalling
```

Custom task:

```bash
go run ./cmd/toolcalling "请查询 Asia/Shanghai 当前时间，并计算 128 乘以 36。"
```

The program does not load `.env` automatically. Model availability is account- and region-dependent.

## JSON Schema subset

The validator supports `type`, `properties`, `required`, `additionalProperties`, `enum`, `minimum`, `maximum`, `minLength`, and `maxLength`. It is not a complete JSON Schema implementation.

## Security limits

Tool handlers must honor context cancellation. This project does not yet implement RBAC, human approval, audit persistence, multi-tenant isolation, or OS/container sandboxing. Do not expose destructive or privileged tools without additional controls.

License: not yet selected; do not assume this snapshot has an open-source license.
