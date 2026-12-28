# Architecture Overview

`go-commerce-microservices` is a 4-service Go microservices monorepo following **Clean Architecture** inside each service (`domain` → `usecase` → `repository` / `delivery`).

## Service Boundaries

| Service | Responsibility | Transport | Data Store |
| --- | --- | --- | --- |
| `api-gateway` | Edge REST API, validation, Redis rate limiter & cache-aside, concurrent summary fan-out (`errgroup`) | HTTP (Gin) `:8080`, gRPC Clients | Redis `:6379` |
| `catalog-service` | Categories, products, SKU variants, soft deletes, atomic stock reservation/release/commit & movement ledger | gRPC `:50053`, Health HTTP `:8083` | PostgreSQL `catalog_db` (GORM) |
| `order-service` | Checkout Saga, authoritative pricing, vouchers, idempotent payments & late-payment auto-refunds, Outbox Relay & Expiration Sweeper | gRPC `:50051`, Health HTTP `:8081` | PostgreSQL `orders_db` (GORM) |
| `notification-service` | Async event consumption via bounded Goroutine worker pool, retry/DLQ handling, audit log queries | RabbitMQ Consumer, gRPC `:50052`, Health HTTP `:8082` | MongoDB `notifications_db` |

## Cross-Cutting Concerns

- **Database-per-Service**: `catalog_db` and `orders_db` are logically isolated databases on PostgreSQL (initialized via `migrations/000_create_dbs.sql`). Cross-service references use IDs (`variant_id`) and immutable snapshots.
- **Transactional Outbox (`order-service`)**: Order creation, payment confirmation, status changes, expirations, and late-payment refunds write an `outbox_events` row inside the same ACID SQL transaction. `OutboxRelay` polls and publishes reliably to RabbitMQ.
- **Configuration (`pkg/config`)**: Generic Viper loader with precedence `ENV > YAML > Defaults`.
- **Observability (`pkg/logger`)**: Structured JSON Zap logger with `X-Request-ID` / `x-request-id` correlation propagated across HTTP → gRPC → RabbitMQ → MongoDB, plus optional async TCP streaming to Logstash (ELK Stack).
- **Graceful Shutdown**: Every service listens for `SIGINT`/`SIGTERM`, marks gRPC health unready, drains active requests/workers, and closes connections cleanly.
