# ADR-001: Hybrid Communication (HTTP + gRPC + RabbitMQ) & Polyglot Persistence

- **Status:** Accepted
- **Date:** 2026-12-27

## Context
An e-commerce order platform must serve external HTTP/JSON clients, execute low-latency synchronous internal reads/writes, handle asynchronous notification side effects reliably, and store different data shapes (relational transactions, append-only audit timelines, ephemeral cache/rate-limit counters).

## Decision
1. **HTTP/REST (Gin) at the Edge**: External clients interact exclusively with `api-gateway` over JSON/HTTP for maximum compatibility and simple debugging.
2. **gRPC (Protobuf) for Synchronous Internal Calls**: `api-gateway` calls `order-service` and `notification-service` over strongly typed Protobuf contracts with correlation metadata (`x-request-id`).
3. **RabbitMQ for Asynchronous Events**: `order-service` publishes `order.created` and `order.status_updated` events to a durable topic exchange (`commerce.events`). `notification-service` consumes them using manual ACKs, bounded goroutine workers, retries, and a Dead-Letter Queue (`notification.order_events.dlq`).
4. **Polyglot Persistence**:
   - **PostgreSQL (GORM)** for ACID order & order-item transactions.
   - **MongoDB** for flexible, append-only notification audit logs.
   - **Redis** for sub-millisecond order caching (`cache-aside`) and fixed-window API rate limiting.

## Consequences
- **Positive:** Loose coupling between order commits and notification delivery; strong type safety internally; each datastore matches its access pattern; clear portfolio demonstration of real-world microservices trade-offs.
- **Trade-off:** Order creation uses best-effort event publishing after DB commit. For strict exactly-once guarantees under broker outages, a Transactional Outbox table could be added in a future iteration.
