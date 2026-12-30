# Aecorin — Article 05: Multi-Agent Scheduler

Author: AECORIN  
Module: `github.com/aecorin/aecorin`  
Go: 1.23+

This increment adds a bounded-concurrency Multi-Agent task scheduler on top of the existing LLM, Tool Calling, Runtime and HTTP Mesh packages.

## New package: `pkg/scheduler`

- `Planner` / `StaticPlanner`: split a user goal into independently executable subtasks. `PlannerFunc` adapts custom or model-backed planners.
- `Supervisor`: top-level entry point that delegates a request to the scheduler.
- `Worker` / `WorkerRegistry`: register and discover named workers.
- `Scheduler`: dispatch subtasks through a fixed-size worker pool and enforce `MaxConcurrency`.
- `Aggregator` / `TextAggregator`: collect results in planner order and create a summary.
- `MeshWorker` / `MeshHandler`: adapt the Article 04 `pkg/mesh` HTTP transport so a worker can execute on a separate Agent process.

## Run the demonstration

```bash
go run ./cmd/scheduler
```

Expected output:

```text
完成 3 个子任务
任务：设计 Go Multi-Agent Scheduler
1. [researcher] 研究结果：收集 Go Multi-Agent 的通信模式
2. [analyst] 分析结果：分析 Scheduler 与 Worker Pool 的架构
3. [writer] 整理结果：整理可落地的工程实现方案
```

## Verify

```bash
gofmt -w .
go vet ./...
go test ./...
go test -race ./...
go build ./...
```

The scheduler tests include:

- splitting a parent request into multiple subtasks;
- running several workers concurrently while asserting the concurrency ceiling;
- preserving planner order in aggregated results;
- retaining successful sibling results when one worker fails;
- propagating context deadlines;
- a real HTTP round trip through two independent `mesh.Node` instances using `httptest` and `MeshWorker`.

## Design boundaries

- The default example uses a deterministic `StaticPlanner`; it does not make an LLM call to plan tasks. A model-backed planner can implement the `Planner` interface in a later increment.
- The local worker pool provides bounded concurrency in one process. Remote workers are supported through `MeshWorker`, reusing Article 04's HTTP Mesh. The demo command focuses on local orchestration; the integration test proves remote execution through HTTP.
- Worker errors are stored in individual `Result` values. The scheduler returns successful sibling results and a summary; it does not fail the whole request for one worker error.
- Cancellation depends on workers respecting `context.Context`. A worker that ignores context cannot be forcibly stopped by Go.
- This version has no durable scheduler queue, task lease, retry policy, idempotency key, distributed lock, or exactly-once guarantee. The queue is an in-memory channel scoped to one `Run` call.
- `MeshWorker` inherits Article 04's security boundary: the current Mesh prototype is intended for trusted networks, not unauthenticated public Internet exposure.

## New and relevant files

```text
pkg/scheduler/
  types.go
  planner.go
  registry.go
  scheduler.go
  supervisor.go
  aggregator.go
  mesh.go
  scheduler_test.go
cmd/scheduler/main.go
```
