# Aecorin（06）：从零构建 AI Gateway，统一管理所有大模型 API

**作者：AECORIN**  
**项目：Aecorin**  
**语言：Go 1.23+**  
**模块：`github.com/aecorin/aecorin`**

本次增量新增 `pkg/gateway` 和 `cmd/gateway`，在原有 LLM Provider Adapter 之上提供统一 HTTP 入口。

## 能力

- Provider Registry：注册 OpenAI、Claude、Gemini 等 `llm.Model` 实现。
- Model Registry：将公开模型别名映射到 Provider 名称和上游模型 ID。
- Request Proxy：接收 OpenAI Chat Completions 风格请求，转换为 Aecorin `llm.Request`。
- SSE Proxy：将 Provider 的增量文本转换为 OpenAI 风格 SSE chunk，并输出 `[DONE]`。
- API Compatibility：`POST /v1/chat/completions`、`GET /v1/models`、`GET /healthz`。
- Unified Errors：统一 JSON 错误结构、HTTP 状态码和错误代码。
- Timeout / Body Limit：请求级 Context 超时和请求体大小限制。

## 配置

复制 `.env.example` 并设置需要使用的环境变量。启动时只注册同时提供 API Key 和 Model ID 的 Provider。

```bash
export AECORIN_GATEWAY_ADDR=:8080
export OPENAI_API_KEY=your-openai-key
export OPENAI_MODEL=your-openai-model-id
export OPENAI_PUBLIC_NAME=fast

export CLAUDE_API_KEY=your-claude-key
export CLAUDE_MODEL=your-claude-model-id
export CLAUDE_PUBLIC_NAME=reasoning

export GEMINI_API_KEY=your-gemini-key
export GEMINI_MODEL=your-gemini-model-id
export GEMINI_PUBLIC_NAME=multimodal

go run ./cmd/gateway
```

Base URL 可通过 `OPENAI_BASE_URL`、`CLAUDE_BASE_URL`、`GEMINI_BASE_URL` 覆盖，便于使用兼容服务或测试环境。

## 调用

```bash
curl http://localhost:8080/v1/models

curl http://localhost:8080/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{
    "model": "fast",
    "messages": [
      {"role": "system", "content": "Be concise."},
      {"role": "user", "content": "Explain Go context."}
    ]
  }'
```

流式调用：

```bash
curl -N http://localhost:8080/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"fast","stream":true,"messages":[{"role":"user","content":"Explain Go context."}]}'
```

## 验证

```bash
gofmt -w .
go vet ./...
go test ./...
go test -race ./...
go build ./...
```

Gateway 测试通过 `httptest` 启动真实 HTTP Server，并分别连接 Aecorin 的 OpenAI、Claude、Gemini Provider Adapter；验证请求格式转换、模型映射、SSE 代理和错误响应。测试不访问真实厂商公网 API，也不需要真实 API Key。

## 当前兼容性边界

这是 OpenAI Chat Completions **文本请求子集**的兼容入口，不宣称完整实现 OpenAI API：

- 支持 `system`、`user`、`assistant` 消息、`max_tokens` 和 `stream`。
- 当前拒绝 `temperature`、`top_p` 等未接入统一 LLM Request 的参数，避免静默忽略。
- 暂不支持工具调用、多模态输入、图像/音频、JSON Schema 输出、供应商专属参数和完整 token usage 统计。
- `usage` 暂不返回，避免伪造 token 统计。
- Provider 层的流式协议由现有适配器负责解析，Gateway 负责重新编码为统一 SSE 格式。
- 流式响应一旦发送 HTTP 200，后续上游错误通过 SSE `data` 错误对象传递；客户端应检查流内错误事件。
- 示例未启用 Gateway 身份认证、租户隔离、配额、计费、审计、限流和熔断，不应直接暴露到公网。
- Provider 注册表和模型映射为进程内配置，不提供动态热更新或持久化。

## 新增文件

```text
pkg/gateway/
  registry.go
  types.go
  server.go
  server_test.go
cmd/gateway/
  main.go
```
