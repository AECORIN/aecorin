# Aecorin（07）：实现 LLM Router，让 AI 根据任务自动选择合适的大模型

**作者：AECORIN**  
**项目：Aecorin**  
**语言：Go 1.23+**  
**模块：`github.com/aecorin/aecorin`**

本篇在第六篇 AI Gateway 上新增 `pkg/router`，为统一入口增加模型能力筛选、策略排序、运行时延迟统计、健康状态和失败降级。

## 新增能力

- Model Capability：按 `text`、`streaming`、`tools`、`vision`、`reasoning`、`code` 等能力筛选候选模型。
- Routing Policy：支持 `priority`、`cost`、`latency`、`balanced` 四种策略。
- Rule Engine：按任务匹配规则，附加能力要求、排除 Provider 和成本上限；规则按声明顺序匹配，第一条命中规则生效。
- Cost Strategy：按输入和输出每百万 Token 价格之和进行成本排序。它是候选模型的成本代理指标，不是对单次请求账单的精确预测。
- Latency Strategy：使用 EWMA 记录实际请求延迟并排序。
- Health Check：请求失败计数、冷却期、状态查询，以及显式 `CheckHealth` 主动探测。
- Fallback：非流式请求按候选排序依次尝试；流式请求仅在第一个内容 Chunk 发出前允许切换模型，避免重复输出。
- Gateway Integration：`model: "auto"` 进入自动路由，原有具名模型别名保持兼容。

## 快速启动

先配置 `.env.example` 中的 API Key、Model ID 和路由元数据，然后导出环境变量并启动：

```bash
set -a
source .env.example
set +a

go run ./cmd/gateway
```

每个 Provider 的能力和价格必须按实际模型填写。例如，只有确认某个模型适合代码任务后，才把 `code` 加入对应的 `*_CAPABILITIES`：

```bash
export OPENAI_CAPABILITIES=text,streaming,code,reasoning
export OPENAI_INPUT_COST_PER_1M=2.5
export OPENAI_OUTPUT_COST_PER_1M=10
export OPENAI_PRIORITY=10
```

示例价格仅用于说明配置格式，不代表任何厂商的当前价格。

## 自动路由调用

```bash
curl http://localhost:8080/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{
    "model": "auto",
    "task": "code",
    "strategy": "balanced",
    "messages": [
      {"role": "user", "content": "Review this Go function and suggest improvements."}
    ]
  }'
```

流式自动路由：

```bash
curl -N http://localhost:8080/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{
    "model": "auto",
    "task": "general",
    "stream": true,
    "strategy": "latency",
    "messages": [{"role": "user", "content": "Explain Go context."}]
  }'
```

查看模型健康和延迟状态：

```bash
curl http://localhost:8080/v1/router/status
```

## 路由策略

| 策略 | 选择方式 | 适用场景 |
|---|---|---|
| `priority` | 优先级数值较小者优先 | 固定主备顺序 |
| `cost` | 输入价 + 输出价较低者优先 | 成本优先 |
| `latency` | EWMA 延迟较低者优先 | 响应速度优先 |
| `balanced` | 成本和延迟归一化后各占 50% | 成本与速度折中 |

任务名 `code`、`coding`、`programming` 会要求 `code` 能力；`reasoning`、`analysis` 要求 `reasoning`；`vision`、`image` 要求 `vision`；`tools`、`tool-calling` 要求 `tools`；其他任务默认要求 `text`。`stream: true` 还会附加 `streaming` 能力要求。

配置规则可以进一步限制模型：

```go
router.Config{
    DefaultStrategy: router.StrategyBalanced,
    Rules: []router.Rule{
        {
            Task: "code",
            Strategy: router.StrategyLatency,
            RequiredCapabilities: []router.Capability{router.CapabilityCode},
            ExcludedProviders: []string{"provider-to-avoid"},
            MaxOutputCostPer1M: 20,
        },
    },
}
```

## 健康检查和降级说明

- Provider 请求失败后会更新失败次数和延迟 EWMA。
- 连续失败达到 `FailureThreshold` 后进入 `Cooldown` 冷却期；冷却期内不会被选中。
- 成功请求会清空失败计数和冷却状态。
- `Router.CheckHealth(ctx, modelName)` 会发送一个极短的真实模型请求。主动探测可能产生 Token 消耗，生产环境应由受控的后台任务调用，不应在每个用户请求前执行。
- 流式请求在内容已输出后不自动切换 Provider，防止重复或拼接不一致的输出。
- 所有候选均失败时返回统一 Gateway 错误；没有能力匹配的模型或没有健康模型时返回服务不可用错误。

## 验证

```bash
gofmt -w .
go vet ./...
go test ./...
go test -race ./...
go build ./...
```

测试使用 `httptest` 启动本地上游 HTTP Server，并通过真实的 Aecorin OpenAI Provider Adapter 验证请求、SSE 和 Provider 故障切换。测试不访问厂商公网 API，也不需要真实 API Key。

## 当前边界

- 能力标签和价格由部署者配置；Router 不会自行推断模型是否真正支持视觉、工具调用或代码任务。
- 成本策略使用输入价与输出价之和作为排序代理值，没有根据每次请求的精确 Token 数预测账单。
- 延迟是进程内 EWMA 统计；新模型没有历史数据时使用 10 秒的保守初始值。
- 健康状态、价格、规则和延迟数据都保存在内存中，重启后重置；没有跨实例共享状态。
- 不包含动态配置中心、全局配额、计费、租户隔离、熔断持久化和分布式一致性。
- 本篇的真实 Provider 测试是本地 `httptest` 上游模拟，验证 Adapter 的 HTTP 协议链路，不代表已经对真实公网模型 API 完成验收。

## 新增和修改文件

```text
pkg/router/
  types.go
  router.go
  router_test.go
pkg/gateway/
  types.go             # 增加 task / strategy 和 Router 集成
  server.go            # 增加 model=auto、SSE 自动路由和状态接口
  router_test.go       # Provider Adapter 故障切换与 SSE 集成测试
cmd/gateway/
  main.go              # 注册 Provider、能力、成本和路由策略
.env.example           # 路由配置示例
```
