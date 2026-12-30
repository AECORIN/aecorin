# Aecorin — Article 04: Multi-Agent Communication Mesh

Author: AECORIN  
Module: `github.com/aecorin/aecorin`  
Go: 1.23+

This increment adds a lightweight HTTP communication network for independent Agent processes.

## Added package

- `pkg/mesh`: Agent Identity, peer Registry, Message Protocol, HTTP Transport, Message Router (`Node.Send`), heartbeat, TTL expiry, request timeout and inbound handler dispatch.
- `examples/mesh`: starts two independent HTTP Agent nodes on separate TCP listeners and sends a request from Planner to Researcher.
- `cmd/mesh`: runnable two-node demonstration.

## Run

```bash
go run ./cmd/mesh
```

Expected output resembles:

```text
response from researcher-01: Research result for: Go Multi-Agent communication
```

## Verify

```bash
gofmt -w .
go vet ./...
go test ./...
go test -race ./...
go build ./...
```

## Design choices

- HTTP is the first transport. WebSocket is intentionally not included: request/response communication is sufficient for this stage, and HTTP keeps deployment and testing simple.
- `Registry` stores peer identity, endpoint and last heartbeat time. Expired peers cannot be routed to.
- `Message` carries an ID, sender, recipient, type, payload, creation time and optional deadline.
- `Node.Send` is the routing entry point. It resolves the destination through the registry and sends the envelope over HTTP.
- `Heartbeat` both refreshes the local peer lease and lets the remote node learn the sender endpoint. `StartHeartbeats` periodically refreshes known peers.
- Request cancellation/deadlines are propagated to the receiving handler. Handlers must cooperate with `ctx.Done()`.

## Important limitations

This is a minimal trusted-network prototype, not a production-secure message broker:

- No TLS configuration, authentication, authorization, signatures or replay protection are implemented. Do not expose these endpoints to the public Internet. Add mTLS or signed credentials before production use.
- Heartbeat announcements are trusted. Without authentication, a hostile caller could attempt to register a forged peer identity or endpoint.
- No durable message queue, delivery acknowledgement store, automatic retry, deduplication, ordering guarantee or exactly-once delivery exists. A message ID is a correlation identifier, not a deduplication guarantee.
- HTTP is synchronous request/response. WebSocket, streaming, pub/sub and broker-backed fan-out are future extensions, not part of this release.
- Peer discovery is static/bootstrap-based: configure at least one peer endpoint, then heartbeat exchanges peer information. There is no multicast or global directory service.
- The registry is in-memory and each process maintains its own view of the network.
