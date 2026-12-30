# Aecorin — Article 03: Agent Runtime

Author: AECORIN  
Project: `github.com/aecorin/aecorin`

This increment adds a task-oriented Agent Runtime on top of Articles 01 and 02.

## Added packages

- `pkg/runtime`: Agent Definition Registry, task state model, Runtime lifecycle, worker pool, cancellation, recovery.
- `pkg/runtime/memory_store.go`: in-memory TaskStore for tests and examples.
- `pkg/runtime/file_store.go`: JSON-file TaskStore with atomic file replacement for restart recovery.
- `examples/runtime`: a small runnable Agent definition.
- `cmd/runtime`: command-line Runtime example.

## Run

```bash
go run ./cmd/runtime
```

The example writes task records to `./data/tasks`. Run it again after an interrupted process to see unfinished queued/running tasks recovered and re-queued.

## Verify

```bash
gofmt -w .
go vet ./...
go test ./...
go test -race ./...
go build ./...
```

## Recovery semantics and limitations

- `queued` and interrupted `running` tasks are re-queued on startup.
- A recovered running task may execute again. This is **at-least-once** execution, not exactly-once execution. Agent handlers that call external systems should use idempotency keys.
- `FileStore` is a small single-process persistence implementation, not a distributed database. It does not provide cross-process locking, retention, indexing, or replicated durability.
- A process killed while a handler is performing an external side effect may leave the external side effect completed while the task still appears unfinished. Recovery can repeat it.
- Cancellation is cooperative. Agent handlers must observe `ctx.Done()` and pass the context to downstream calls. Go cannot forcibly terminate a handler that ignores its context.
- This stage does not yet implement distributed workers, leases, retries/backoff, workflow DAGs, human approval, RBAC, or a sandbox.

No third-party Go modules are required. Go 1.23 or later.
