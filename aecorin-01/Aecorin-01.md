# Aecorin（01）：使用 Go 从零构建统一大模型客户端，让不同模型使用同一套接口

> **Aecorin：使用 Go 从零构建 AI Agent 工程平台**
>
> Author：**AECORIN**  
> Project：**Aecorin — Open Source AI Agent Platform Built with Go**  
> 本篇模块：Unified LLM Client  
> 本篇代码状态：本地实现与自动化测试已完成；真实 API 集成测试等待有效密钥和账户模型配置后执行。

---

## 01. 为什么需要统一大模型客户端？

今天开发一个 AI 应用，通常不会只接入一家模型服务。

一个项目可能在开发阶段使用 OpenAI，在复杂推理任务中使用 Claude，在多模态或成本敏感的任务中使用 Gemini，后续还可能接入 DeepSeek、Qwen 或本地 Ollama 模型。

问题在于：**不同模型提供商并没有使用同一套 API 协议。**

以文本生成和流式响应为例：

| 提供商 | 普通请求 | 流式请求 | 主要差异 |
|---|---|---|---|
| OpenAI | `POST /v1/responses` | Responses SSE | 使用 `input`、`instructions`，流式文本通过 `response.output_text.delta` 事件返回 |
| Claude | `POST /v1/messages` | Messages SSE | 使用 `messages`、`system`、`max_tokens`，流式内容通过 `content_block_delta` 返回 |
| Gemini | `POST /v1beta/models/{model}:generateContent` | `:streamGenerateContent?alt=sse` | 使用 `contents`、`parts`、`generationConfig`，流式内容位于候选内容的 `parts[].text` |

它们的认证方式也不完全一致：OpenAI 使用 Bearer Token；Claude 当前 API 支持 Bearer 认证，并要求带上 `anthropic-version`；Gemini Developer API 使用 `x-goog-api-key`。

官方协议说明：

- OpenAI：[Responses API 流式响应](https://developers.openai.com/api/docs/guides/streaming-responses)
- Claude：[Messages API](https://platform.claude.com/docs/en/api/messages)、[Streaming messages](https://platform.claude.com/docs/en/build-with-claude/streaming)、[API versions](https://platform.claude.com/docs/en/api/versioning)
- Gemini：[Generate Content API](https://ai.google.dev/api/generate-content)

如果业务代码直接依赖这些差异，随着 Provider 增多，代码就会变成大量 `if/else`：

```go
if provider == "openai" {
    // OpenAI 请求结构、响应解析、SSE 事件
} else if provider == "claude" {
    // Claude 请求结构、响应解析、SSE 事件
} else if provider == "gemini" {
    // Gemini 请求结构、响应解析、SSE 事件
}
```

这不只是代码难看，更会影响后面的 Agent Runtime、Tool Calling 和 AI Gateway。每个业务模块都要重新理解一遍模型供应商的协议。

Aecorin 因此需要先构建一个底层能力：**统一大模型客户端（Unified LLM Client）。**

它的目标不是把三家 API 伪装成完全一样，而是把共同的业务语义抽象出来，将协议差异限制在 Provider 内部。

## 02. 本篇最终要实现什么？

本篇交付一个可独立构建和测试的 Go 模块：

1. 使用 `Model` Interface 统一普通请求与流式请求。
2. 使用 `Provider Registry` 注册和查找模型 Provider。
3. 实现 OpenAI Responses API Provider。
4. 实现 Claude Messages API Provider。
5. 实现 Gemini Generate Content API Provider。
6. 使用统一 SSE Reader 读取事件，再由 Provider 解析各自的事件结构。
7. 为统一客户端加入请求超时和有限重试。
8. 使用 `httptest` 验证每个 Provider 的请求协议和响应适配。
9. 提供可选真实 API 集成测试；没有密钥时明确跳过，不伪造真实模型调用结果。

本篇暂时只覆盖文本输入和文本输出。Tool Calling、多模态、Token 统计、模型健康检查和智能路由会在后续文章中逐步加入。

## 03. 设计原则：统一语义，不统一底层协议

统一客户端只需要让业务层理解几件事：

- 要调用哪个 Provider？
- 要使用哪个模型？
- 系统指令是什么？
- 对话消息是什么？
- 最多生成多少 Token？
- 最终文本是什么？
- 是否需要逐块接收文本？

这些内容定义在 `pkg/llm` 中。Provider 则负责把统一请求翻译成供应商自己的 API 格式。

### 3.1 整体架构

```text
                       Aecorin Application
                                |
                                v
                       +------------------+
                       |    llm.Client    |
                       | Timeout / Retry  |
                       +------------------+
                                |
                                v
                       +------------------+
                       | Provider Registry|
                       +------------------+
                         |       |       |
               +---------+       |       +---------+
               v                 v                 v
        +-------------+   +-------------+   +-------------+
        | OpenAI      |   | Claude      |   | Gemini      |
        | Provider    |   | Provider    |   | Provider    |
        +-------------+   +-------------+   +-------------+
               |                 |                 |
               v                 v                 v
        Responses API      Messages API      GenerateContent API
               |                 |                 |
               +-----------------+-----------------+
                                 |
                                 v
                     Unified llm.Response / Chunk
```

### 3.2 请求数据流

普通请求的执行过程：

1. 应用调用 `llm.Client.Generate`。
2. Client 根据 Provider 名称从 Registry 获取 Model。
3. Client 创建带超时的 Context。
4. Provider 将统一 `llm.Request` 转换成各自的 JSON 请求。
5. Provider 发送 HTTP 请求，并解析供应商响应。
6. Provider 返回统一的 `llm.Response`。

流式请求基本相同，但响应体不会一次性读取。Provider 按 SSE 事件逐步提取文本，通过回调把 `llm.Chunk` 交给业务层。

### 3.3 关键设计决定

**第一，Provider 不应该把供应商原始 JSON 泄漏到业务层。** 业务层依赖 `llm.Request`、`llm.Response` 和 `llm.Chunk`。

**第二，SSE 的通用格式解析与 Provider 事件解析分开。** SSE Reader 只负责识别 `event` 和 `data` 字段；OpenAI、Claude、Gemini 的事件语义仍由各自 Provider 处理。

**第三，超时和重试放在统一 Client 层。** 这样后续增加新 Provider 时，不需要复制一套重试逻辑。

**第四，流式请求不能无条件重试。** 如果已经把部分文本交给调用方，再从头重试就可能重复输出。Aecorin 只允许在还没有任何文本输出时重试流式请求。

## 04. 项目目录

本篇源码采用 Aecorin 主仓库的目录组织方式，后续模块可以继续增加，而不需要另起一个不相关的 Demo 项目。

```text
aecorin/
├── cmd/
│   └── example/
│       └── main.go
├── pkg/
│   ├── llm/
│   │   ├── client.go
│   │   ├── registry.go
│   │   ├── registry_test.go
│   │   └── types.go
│   └── provider/
│       ├── openai/
│       │   ├── openai.go
│       │   └── openai_test.go
│       ├── claude/
│       │   ├── claude.go
│       │   └── claude_test.go
│       ├── gemini/
│       │   ├── gemini.go
│       │   └── gemini_test.go
│       └── internal/
│           ├── httpx/
│           │   ├── httpx.go
│           │   └── httpx_test.go
│           └── sse/
│               ├── sse.go
│               └── sse_test.go
├── tests/
│   └── integration/
│       └── real_api_test.go
├── .env.example
├── .gitignore
├── go.mod
└── README.md
```

各目录职责：

| 目录 | 职责 |
|---|---|
| `pkg/llm` | 通用请求、响应、Model Interface、Provider Registry、Client |
| `pkg/provider/openai` | OpenAI Responses API 适配 |
| `pkg/provider/claude` | Claude Messages API 适配 |
| `pkg/provider/gemini` | Gemini Generate Content API 适配 |
| `pkg/provider/internal/httpx` | JSON HTTP 请求、错误响应和重试信息提取 |
| `pkg/provider/internal/sse` | SSE 通用字段解析 |
| `tests/integration` | 需要真实 API Key 的端到端测试 |
| `cmd/example` | 可运行的命令行调用示例 |

`go.mod`：

```go
module github.com/aecorin/aecorin

go 1.23.0
```

本篇只使用 Go 标准库，没有引入第三方 Go 模块。为便于文章阅读，下面展示关键接口、协议结构和调用方式；可直接构建的完整实现、测试、示例程序和配置文件均在随文提供的 `aecorin-01` 源码项目中。正式发布到 GitHub 后，应将本节代码版本与对应 Commit/Tag 一并更新。`go 1.23.0` 是本次源码的最低语言版本声明；本地自动化测试环境为 Go 1.23.2。Go 官方发布记录显示，截至 2026 年 12 月 27 日，Go 1.27.5 已于 2026 年 12 月 8 日发布。该实现保持 Go 1.23 的最低语言版本要求，可以在较新的 Go 工具链中继续构建。参考：[Go 官方发布记录](https://go.dev/doc/devel/release)。

## 05. 定义统一 Model Interface

统一客户端最重要的部分不是 HTTP，而是接口边界。

本篇将模型请求抽象成 `Request`，普通响应抽象成 `Response`，流式响应抽象成 `Chunk`。

文件：`pkg/llm/types.go`

```go
package llm

import (
    "context"
    "errors"
    "fmt"
    "strings"
)

type Message struct {
    Role    string `json:"role"`
    Content string `json:"content"`
}

type Request struct {
    Model     string    `json:"model"`
    System    string    `json:"system,omitempty"`
    Messages  []Message `json:"messages"`
    MaxTokens int       `json:"max_tokens,omitempty"`
}

type Response struct {
    ID           string `json:"id,omitempty"`
    Model        string `json:"model,omitempty"`
    Content      string `json:"content"`
    FinishReason string `json:"finish_reason,omitempty"`
}

type Chunk struct {
    Text string `json:"text"`
}

type Model interface {
    Generate(ctx context.Context, req Request) (Response, error)
    Stream(ctx context.Context, req Request, onChunk func(Chunk) error) error
}
```

这里选择回调方式处理流式响应，而不是在 `Model` Interface 中暴露供应商专属的 Stream 对象。

```go
Stream(ctx, request, func(chunk Chunk) error)
```

这样有几个好处：

- 调用方不需要了解 SSE。
- Provider 能在收到一段文本后立即回调。
- 调用方可以通过返回错误主动终止流。
- Context 可以统一控制整个流式请求的生命周期。

请求需要先通过统一校验：模型名称不能为空；至少包含一条消息；消息角色限定为 `user` 或 `assistant`；内容不能为空；`MaxTokens` 不能为负数。系统指令通过独立的 `System` 字段传递。

默认最大输出 Token 数在 `Request.OutputTokenLimit()` 中设为 1024。Claude 的 Messages API 要求明确提供 `max_tokens`，而 OpenAI 与 Gemini 分别映射到自己的参数字段。

注意：这里的统一结构是本篇文本客户端的第一版边界，并不表示三个供应商的所有高级能力完全相同。工具调用、多模态输入和结构化输出会在后续版本中扩展统一请求结构。

## 06. Provider Registry：让模型接入变成注册行为

如果业务层自己创建 Provider，就会重新引入大量供应商分支判断。

Registry 负责维护一个名称到 `Model` 的映射：

```text
openai  -> OpenAI Provider
claude  -> Claude Provider
gemini  -> Gemini Provider
```

文件：`pkg/llm/registry.go`

实现中使用 `sync.RWMutex` 保护注册表：注册使用写锁，查询和枚举使用读锁。

核心调用方式：

```go
registry := llm.NewRegistry()

if err := registry.Register("openai", openai.New(openai.Config{
    APIKey: os.Getenv("OPENAI_API_KEY"),
})); err != nil {
    log.Fatal(err)
}

if err := registry.Register("claude", claude.New(claude.Config{
    APIKey: os.Getenv("ANTHROPIC_API_KEY"),
})); err != nil {
    log.Fatal(err)
}
```

Registry 会将 Provider 名称统一转成小写并去除首尾空格；空名称、nil Provider 和重复注册都会返回错误。

这意味着新增 Provider 时，只需实现 `llm.Model`，然后注册到 Registry。已有业务调用方式不需要跟着改变。

## 07. 统一 Client：超时、重试和调用入口

Registry 解决的是 Provider 的发现问题。统一 Client 解决的是调用策略问题。

`llm.Client` 提供两个入口：

```go
response, err := client.Generate(ctx, "openai", request)

err := client.Stream(ctx, "claude", request, func(chunk llm.Chunk) error {
    fmt.Print(chunk.Text)
    return nil
})
```

### 7.1 Timeout

Client 使用 `context.WithTimeout` 为请求创建一个统一的截止时间。

本项目示例的默认超时为 60 秒，命令行示例将其设为 75 秒，真实集成测试设为 90 秒。业务调用者仍可以传入已有 Context；如果父 Context 的截止时间更早，会优先生效。

超时不是让 HTTP 客户端在后台无限等待，而是将取消信号传递到 Provider 发起的 HTTP 请求中。

### 7.2 Retry

默认重试参数：

| 参数 | 默认值 |
|---|---:|
| 最大尝试次数 | 3 次（包含第一次请求） |
| 初始等待 | 200 ms |
| 最大等待 | 2 s |

可重试错误包括：

- HTTP 408 Request Timeout
- HTTP 429 Too Many Requests
- HTTP 5xx 服务端错误
- 可识别的网络错误

需要特别注意：模型生成请求通常不是天然幂等的。网络连接在请求已被服务端处理、但客户端尚未收到响应时中断，客户端无法仅凭网络错误判断服务端是否已经完成计费。因此，网络错误重试可能造成重复请求或重复计费。本文展示的是有次数上限的基础策略；生产系统应根据 Provider 的幂等能力、业务预算和错误类型调整重试范围，并记录每次尝试。

HTTP 400 等普通客户端错误不会重试。`Retry-After` 响应头会被读取，但等待时间不会超过配置的最大等待值。Context 被主动取消或已经超时，也不会继续重试。

### 7.3 为什么流式重试更严格？

假设模型已经输出：

```text
The answer is
```

然后连接中断。如果客户端从头开始重试，新的流可能再次输出：

```text
The answer is 42.
```

此时调用方就会看到重复内容。

因此，Client 的流式重试规则是：**在尚未向调用方输出文本之前，遇到可重试错误可以重新请求；一旦已经输出任意文本，就返回错误，不自动重放。**

这种处理不能保证流式请求永远成功，但能避免客户端悄悄重复输出内容。需要自动恢复的长流式任务，后续应结合 Provider 支持的续传机制、事件游标和应用层幂等策略设计。

相关实现在 `pkg/llm/client.go`，其中重试次数、指数退避、`Retry-After`、Context 取消和已输出文本判断都集中管理。

## 08. 实现三个 Provider

三个 Provider 都实现同一个接口：

```go
Generate(context.Context, llm.Request) (llm.Response, error)
Stream(context.Context, llm.Request, func(llm.Chunk) error) error
```

但各自的请求体、认证头、普通响应和 SSE 事件都由各自的适配器处理。

### 8.1 OpenAI Provider：Responses API

OpenAI 使用：

```text
POST https://api.openai.com/v1/responses
Authorization: Bearer <OPENAI_API_KEY>
Content-Type: application/json
```

统一请求被转换为 Responses API 请求：

```json
{
  "model": "gpt-6.3-astra",
  "instructions": "You are a concise assistant.",
  "input": [
    {
      "role": "user",
      "content": "Explain a unified model client."
    }
  ],
  "max_output_tokens": 300
}
```

流式请求会额外设置 `stream: true`。OpenAI Responses API 使用语义化事件，其中 `response.output_text.delta` 表示文本增量，`response.completed` 表示响应完成；如果收到失败、不完整或错误事件，Provider 会返回错误，而不是把部分文本当成完整结果。

本项目使用 Responses API，而不是将 Chat Completions 作为新项目默认实现。OpenAI 当前的流式指南以 Responses API 作为默认方式，并要求调用方区分完成、失败和不完整事件。参考：[OpenAI Streaming API responses](https://developers.openai.com/api/docs/guides/streaming-responses)。

对应源码：

- `pkg/provider/openai/openai.go`
- `pkg/provider/openai/openai_test.go`

### 8.2 Claude Provider：Messages API

Claude 使用：

```text
POST https://api.anthropic.com/v1/messages
Authorization: Bearer <ANTHROPIC_API_KEY>
anthropic-version: 2026-10-21
Content-Type: application/json
```

请求结构：

```json
{
  "model": "claude-sonnet-5-6",
  "max_tokens": 300,
  "system": "You are a concise assistant.",
  "messages": [
    {
      "role": "user",
      "content": "Explain a unified model client."
    }
  ]
}
```

Claude 的系统指令是顶层 `system` 字段，消息放在 `messages` 中。流式响应会产生 `content_block_delta` 等事件，其中 `delta.type` 为 `text_delta` 时，`delta.text` 就是新增文本；`message_stop` 表示消息流结束。

这里使用 API 版本 `2026-10-21`。截至 2026 年 12 月 27 日，Anthropic 官方 API Overview 使用该版本示例，并要求请求携带 `anthropic-version`。认证使用 `Authorization: Bearer`；Anthropic 当前文档同时说明可使用传统 `x-api-key` 作为替代方式，但同一个请求只应使用一种认证头。参考：[Anthropic API Overview](https://platform.claude.com/docs/en/api/overview)、[Developer API keys](https://platform.claude.com/docs/en/manage-claude/api-keys)。本篇没有发送 `temperature` 等采样参数，以避免把不同模型和 API 版本的参数差异伪装成通用能力。

对应源码：

- `pkg/provider/claude/claude.go`
- `pkg/provider/claude/claude_test.go`

### 8.3 Gemini Provider：Generate Content API

Gemini 使用：

```text
POST https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent
x-goog-api-key: <GEMINI_API_KEY>
Content-Type: application/json
```

统一请求会被转换为 Gemini 的 `contents`、`parts` 和 `generationConfig`：

```json
{
  "systemInstruction": {
    "parts": [
      { "text": "You are a concise assistant." }
    ]
  },
  "contents": [
    {
      "role": "user",
      "parts": [
        { "text": "Explain a unified model client." }
      ]
    }
  ],
  "generationConfig": {
    "maxOutputTokens": 300
  }
}
```

需要注意，Gemini 的 Assistant 消息角色在 `contents` 中映射为 `model`，而不是 `assistant`。

流式请求使用：

```text
POST /v1beta/models/{model}:streamGenerateContent?alt=sse
```

每个 SSE `data` 块都是一个 `GenerateContentResponse` 结构。Provider 从 `candidates[].content.parts[].text` 中提取文本，并观察候选项的 `finishReason` 判断是否收到结束状态。

对应源码：

- `pkg/provider/gemini/gemini.go`
- `pkg/provider/gemini/gemini_test.go`

## 09. SSE：统一解析格式，保留供应商事件语义

SSE（Server-Sent Events）是一种基于 HTTP 的服务端事件流格式。一个事件通常由若干字段组成，例如：

```text
event: message
data: {"text":"hello"}

```

通用解析器只需要理解：

- `event:`：事件名称。
- `data:`：事件内容。
- 空行：一个事件结束。
- `:` 开头的行：注释或心跳信息。
- 多行 `data:`：按照 SSE 规则拼接。

Aecorin 的 `pkg/provider/internal/sse/sse.go` 用 `bufio.Reader` 逐行读取，不使用默认上限较小的 `bufio.Scanner` Token 配置。它不负责解释 `response.output_text.delta` 或 `content_block_delta`，因为这些属于不同 Provider 的协议语义。

这样可以把 SSE 格式解析复用起来，同时避免将三个供应商的事件混为一谈。

## 10. 运行示例

### 10.1 环境准备

要求：

- Go 1.23 或更高版本。
- 至少一家模型服务的有效 API Key。
- 对应账号可访问的模型 ID。

复制环境配置模板后设置变量：

```bash
cp .env.example .env
# 编辑 .env，填入你自己的 API Key 和模型 ID
${EDITOR:-vi} .env
set -a
source .env
set +a
```

`.env.example` 中提供了截至 2026 年 12 月 27 日在官方模型文档中可查到的示例模型 ID：OpenAI `gpt-6.3-astra`、Claude `claude-sonnet-5-6`、Gemini `gemini-4-hydrogen`。模型 ID、预览/稳定状态及账户可用性会变化；实际调用前必须以你的服务账号和 Provider 当前模型目录为准。参考：[OpenAI Models](https://developers.openai.com/api/docs/models)、[Claude Models](https://platform.claude.com/docs/en/models/overview)、[Gemini Model Versions](https://docs.cloud.google.com/gemini/platform/models/model-versions)。

注意：本项目没有引入 dotenv 库，程序不会自动读取 `.env` 文件。上面的 `source .env` 是一种加载方式；也可以不使用 `.env`，直接像下面这样逐个 `export` 环境变量。

例如，使用 OpenAI：

```bash
export AECORIN_PROVIDER=openai
export OPENAI_API_KEY="你的 OpenAI API Key"
export OPENAI_MODEL="gpt-6.3-astra"
go run ./cmd/example
```

切换 Claude：

```bash
export AECORIN_PROVIDER=claude
export ANTHROPIC_API_KEY="你的 Anthropic API Key"
export CLAUDE_MODEL="claude-sonnet-5-6"
go run ./cmd/example
```

切换 Gemini：

```bash
export AECORIN_PROVIDER=gemini
export GEMINI_API_KEY="你的 Gemini API Key"
export GEMINI_MODEL="gemini-4-hydrogen"
go run ./cmd/example
```

### 10.2 使用统一接口发送流式请求

在上述环境变量配置完成后，执行：

```bash
go run ./cmd/example -stream
```

CLI 示例在普通模式调用 `Client.Generate`，在 `-stream` 模式调用 `Client.Stream`。切换 Provider 时，业务层调用形式不变；变化的只有环境配置和 Provider 注册对象。

## 11. 测试与验收

Aecorin 的测试分为两个层次，不能混为一谈。

### 11.1 协议适配测试：httptest

本篇使用 Go 标准库 `net/http/httptest` 启动本地 HTTP 服务，验证 Provider 真正发出的 HTTP 请求。

测试覆盖：

| Provider | 请求路径 | 认证头 | 请求字段 | 流式事件 |
|---|---|---|---|---|
| OpenAI | `/v1/responses` | Bearer Token | `model`、`instructions`、`input`、`max_output_tokens` | `response.output_text.delta`、`response.completed` |
| Claude | `/v1/messages` | Bearer Token、`anthropic-version` | `model`、`system`、`messages`、`max_tokens` | `content_block_delta`、`message_stop` |
| Gemini | `/v1beta/models/{model}:generateContent` | `x-goog-api-key` | `systemInstruction`、`contents`、`generationConfig` | SSE `data` 中的 candidates/parts |

此外，`pkg/llm/registry_test.go` 验证 Registry、请求校验、重试、流式重试边界和 Context 超时；`httpx_test.go` 验证 HTTP 错误分类及 `Retry-After`；`sse_test.go` 验证命名事件、多行 data 和 EOF 处理。

运行全部自动化测试：

```bash
go test ./...
```

### 11.2 静态检查、竞态检测和构建

本篇执行以下命令：

```bash
gofmt -w .
go vet ./...
go test ./...
go test -race ./...
go build ./...
```

本次实际验证环境：

| 项目 | 实际环境 |
|---|---|
| 操作系统 | Linux |
| 架构 | amd64 |
| Go | go1.23.2 |
| 第三方 Go 依赖 | 无 |
| `go vet ./...` | 通过 |
| `go test ./...` | 通过 |
| `go test -race ./...` | 通过 |
| `go build ./...` | 通过 |

这里的“通过”来自本地命令实际执行结果，不代表已经对真实模型 API 完成端到端调用。

### 11.3 真实 API 集成测试

项目提供 `tests/integration/real_api_test.go`。测试读取环境变量，分别调用真实 Provider 的普通接口与流式接口，并检查模型输出是否包含指定标记。

运行前需要明确配置：

```bash
export OPENAI_API_KEY="..."
export OPENAI_MODEL="你的账户可用的 OpenAI 模型 ID"

export ANTHROPIC_API_KEY="..."
export CLAUDE_MODEL="你的账户可用的 Claude 模型 ID"

export GEMINI_API_KEY="..."
export GEMINI_MODEL="你的账户可用的 Gemini 模型 ID"

go test ./tests/integration -run TestRealAPI -v
```

真实 API 测试记录应包括：

- 操作系统和 CPU 架构。
- Go 版本。
- Provider 名称。
- 实际使用的模型 ID。
- 普通请求是否成功。
- 流式请求是否成功。
- 若失败，记录 HTTP 状态码、错误类型和请求时间；不得把 API Key 写入日志。

**本次执行状态：真实 API 测试尚未完成。** 当前执行环境没有提供三家服务的 API Key，因此三个 `TestRealAPI_*` 测试均按预期跳过。测试输出明确提示需要设置 `OPENAI_API_KEY`、`ANTHROPIC_API_KEY`、`GEMINI_API_KEY` 以及对应模型 ID。本篇没有声称已经完成真实模型联调，也没有编造真实模型输出。

这一区分非常重要：`httptest` 证明我们的协议适配逻辑符合预期；真实 API 测试才用于验证账户权限、模型可用性、服务端行为和网络环境。

## 12. 工程边界与下一步优化

本篇已经交付三个真实 HTTP Provider，但它仍然是 Aecorin 的第一个基础模块，不应被描述成完整的生产级模型网关。

当前已完成：

- 统一文本请求和响应接口。
- OpenAI、Claude、Gemini 三个 Provider。
- 普通请求和 SSE 文本流。
- Provider Registry。
- 统一 Context 超时。
- 有限重试和 `Retry-After`。
- 已输出文本后的流式重试保护。
- 协议适配与竞态测试。
- 可选真实 API 集成测试。

当前尚未实现：

- Tool Calling 与工具参数 Schema。
- 图片、音频、视频等多模态消息。
- Token Usage 统一统计。
- 模型能力描述和模型目录发现。
- Provider 健康检查与熔断。
- 动态模型路由和成本策略。
- 流式断点续传与跨节点恢复。
- 结构化输出和供应商特有高级参数。

这些能力不应该在第一篇全部堆入一个接口。后续文章会在保持统一接口主线的基础上逐步扩展。

## 13. 本篇验收结果

| 验收项 | 结果 | 说明 |
|---|---|---|
| 至少两个真实模型 Provider | 通过（实现层面） | 已实现 OpenAI、Claude、Gemini 三个官方 API Provider |
| 通过统一接口发起请求 | 通过（协议测试） | 三个 Provider 均通过 `llm.Model` 接口调用 |
| 支持流式响应 | 通过（协议测试） | 三家 SSE 格式分别适配，并映射为统一 `llm.Chunk` |
| 使用 httptest 验证协议适配 | 通过 | 三家普通请求与流式响应测试均完成 |
| 真实 API 测试注明环境和模型配置 | 部分完成 | 集成测试和环境变量已提供；真实密钥未提供，本次未执行真实调用 |
| 超时与重试 | 通过（自动化测试） | 统一 Client 支持超时、有限重试及流式重试边界 |
| 工程检查 | 通过 | vet、test、race、build 均通过 |

## 14. 本篇总结

不同大模型的 API 看起来只是请求地址和 JSON 字段不同，真正麻烦的是认证方式、对话结构、流式事件、错误语义和生命周期都可能不同。

Aecorin 的解决方案不是让业务层到处判断 Provider，而是建立一个稳定的模型调用边界：

- `Model` 定义统一能力。
- `Registry` 管理 Provider。
- `Client` 管理调用策略。
- Provider 处理协议适配。
- SSE Reader 处理通用事件格式。

现在，Aecorin 已经能够通过同一个 `Generate` 或 `Stream` 调用入口，接入 OpenAI、Claude 和 Gemini。

这为后续 Agent 工程能力提供了第一块底座。后面的 Tool Calling 不需要重新实现模型 HTTP 请求，只需要在统一模型请求/响应结构上增加工具定义、工具调用结果和 Provider 适配。

**统一模型客户端不是 Aecorin 的最终产品，而是整个平台对接模型世界的统一入口。**

## 15. 下一篇预告

**《Aecorin（02）：实现 Tool Calling，让 AI 从聊天机器人变成真正能执行任务的智能助手》**

下一篇将在本篇模型客户端基础上增加：

- Tool Registry
- Tool Specification
- JSON Schema Validation
- Tool Executor
- Tool Result
- Agent Loop

让模型不只是输出文本，而是能够根据工具定义生成调用请求，再由 Aecorin 执行工具并把结果交还给模型。

---

## 项目信息

- 项目名称：Aecorin
- 作者：AECORIN
- 开发语言：Go
- 项目定位：Open Source AI Agent Platform Built with Go
- 计划仓库地址：`https://github.com/aecorin/aecorin`
- 本篇代码版本：随文源码包中的本地开发快照，尚未创建 Git Commit / Git Tag
- 完整代码：随文提供 `aecorin-01` 项目源码包；发布到 GitHub 后应以仓库文件和 Tag 为准
- License：尚未确定，正式发布前按项目规范补充

**Built with Go. Designed for AI. Open for Everyone.**
