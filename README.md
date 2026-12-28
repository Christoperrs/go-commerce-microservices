# Go Commerce Microservices

Production-inspired **Go (Golang) E-Commerce Microservices** portfolio project implementing a full order lifecycle across 4 services with Clean Architecture, polyglot persistence (PostgreSQL SQL + MongoDB NoSQL + Redis), gRPC, RabbitMQ, **Saga compensation**, **Transactional Outbox**, atomic anti-overselling inventory, idempotent payments, Docker Compose, optional ELK Stack observability, and GitHub Actions CI/CD.

## Architecture

```mermaid
flowchart LR
    Client[HTTP Client] -->|REST / JSON| GW[api-gateway\nGin + Viper + Zap]
    GW <-->|Cache & Rate Limit| Redis[(Redis)]
    GW -->|gRPC :50053| CS[catalog-service\nSKU + Atomic Stock]
    GW -->|gRPC :50051| OS[order-service\nSaga + Outbox + Payments]
    GW -->|gRPC :50052| NS[notification-service\nWorker Pool + Zap]
    OS -->|gRPC Reserve/Release/Commit| CS
    CS <-->|catalog_db| PG[(PostgreSQL)]
    OS <-->|orders_db| PG
    OS -->|Outbox Relay| MQ[[RabbitMQ\ncommerce.events]]
    MQ -->|Consume + Retry / DLQ| NS
    NS <-->|Audit Logs| Mongo[(MongoDB)]
    GW -.->|TCP JSON optional| LS[Logstash :5000]
    CS -.->|TCP JSON optional| LS
    OS -.->|TCP JSON optional| LS
    NS -.->|TCP JSON optional| LS
    LS --> ES[(Elasticsearch)]
    ES --> KB[Kibana :5601]
```

## Documentation

- [docs/ERD.md](docs/ERD.md) — Complete Mermaid ERD & real-world e-commerce edge-case safeguards
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — Service boundaries, database-per-service, and concurrency patterns
- [docs/openapi.yaml](docs/openapi.yaml) — OpenAPI 3.0.3 API specification (JWT BearerAuth & HMAC Webhook)
- [docs/adr/001-microservices-communication.md](docs/adr/001-microservices-communication.md) — Architecture Decision Record
- [scripts/demo.ps1](scripts/demo.ps1) — Automated end-to-end demo script (Auth → Catalog → Voucher → Checkout → HMAC Payment → Audit Summary)

## Tech Stack & Requirements Coverage

| Requirement | Implementation |
| --- | --- |
| **Go Ecosystem (Gin, GORM, Zap, HTTP, gRPC, Goroutine, Viper)** | 4 services (`api-gateway`, `catalog-service`, `order-service`, `notification-service`), `pkg/logger` (Zap), `pkg/config` (Viper), Goroutine worker pool, `errgroup` fan-out, Outbox Relay & Expiration Sweeper |
| **E-Commerce Domain Safeguards** | Anti-overselling atomic inventory reservation, SKU variants, immutable order/address snapshots, `BIGINT` minor-unit pricing, idempotency keys, voucher quota locking, late-payment auto-refunds, Saga compensation |
| **SQL & NoSQL Databases** | PostgreSQL (`catalog_db` & `orders_db` via GORM), MongoDB (`audit_logs`), Redis (cache-aside + rate limiter) |
| **Message Queue** | RabbitMQ durable topic exchange (`commerce.events`), Transactional Outbox relay, manual ACK, retries, and DLQ (`notification.order_events.dlq`) |
| **Containerization** | Multi-stage non-root `Dockerfile` per service + `docker-compose.yml` with healthchecks |
| **ELK Stack** | Optional `elk` Compose profile (`elasticsearch`, `logstash`, `kibana`) fed by async TCP JSON Zap writer |
| **CI/CD Pipelines** | GitHub Actions: `ci.yml` (`golangci-lint`, `go test -race`, 4-service Docker build matrix) & `release.yml` (GHCR publish on `v*` tags) |

## Quick Start

```bash
# Core 4-service stack + Postgres, MongoDB, Redis, RabbitMQ
docker compose up --build -d

# Optional: include ELK Stack (Elasticsearch + Logstash + Kibana)
LOG_LOGSTASH_ADDR=logstash:5000 docker compose --profile elk up --build -d
```

- **API Gateway:** http://localhost:8080 (`GET /health`)
- **RabbitMQ Management UI:** http://localhost:15672 (`guest` / `guest`)
- **Kibana (with `--profile elk`):** http://localhost:5601

## End-to-End API Walkthrough

### 1. Create Category & Product Variant
```bash
# Create category
curl -s -X POST http://localhost:8080/api/v1/categories \
  -H "Content-Type: application/json" \
  -d '{"name": "Electronics", "slug": "electronics"}'

# Create product with SKU variant & initial stock (price_minor in IDR)
curl -s -X POST http://localhost:8080/api/v1/products \
  -H "Content-Type: application/json" \
  -d '{
    "category_id": "<CATEGORY_ID>",
    "name": "Mechanical Keyboard",
    "description": "Hot-swappable 75% keyboard",
    "variants": [
      {
        "sku": "KB-BLK-RED",
        "attributes_json": "{\"color\":\"black\",\"switch\":\"red\"}",
        "price_minor": 850000,
        "weight_grams": 950,
        "initial_stock": 10
      }
    ]
  }'
```

### 2. Create Voucher
```bash
curl -s -X POST http://localhost:8080/api/v1/vouchers \
  -H "Content-Type: application/json" \
  -d '{
    "code": "HEMAT10",
    "discount_type": "PERCENT",
    "discount_value": 10,
    "min_purchase_minor": 100000,
    "max_discount_minor": 100000,
    "quota": 50
  }'
```

### 3. Idempotent Checkout (Atomic Stock Reserve + Authoritative Pricing + Outbox)
```bash
curl -s -X POST http://localhost:8080/api/v1/orders \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: checkout-demo-001" \
  -d '{
    "customer_id": "cust-101",
    "customer_email": "alice@example.com",
    "voucher_code": "HEMAT10",
    "shipping_address": {
      "recipient_name": "Alice",
      "phone": "08123456789",
      "street": "Jl. Sudirman No. 1",
      "city": "Jakarta",
      "province": "DKI Jakarta",
      "postal_code": "10220"
    },
    "items": [
      {"variant_id": "<VARIANT_ID>", "quantity": 1}
    ]
  }'
```

### 4. Process Payment (Idempotent + Commits Reserved Stock)
```bash
curl -s -X POST http://localhost:8080/api/v1/orders/<ORDER_ID>/payments \
  -H "Content-Type: application/json" \
  -d '{
    "payment_method": "QRIS",
    "provider": "MIDTRANS",
    "provider_ref_id": "mid-demo-001",
    "idempotency_key": "pmt-demo-001",
    "amount_minor": <GRAND_TOTAL_MINOR>
  }'
```

### 5. Concurrent Summary Fan-Out (`order-service` + `notification-service`)
```bash
curl -s http://localhost:8080/api/v1/orders/<ORDER_ID>/summary
```

## Running Tests Locally (requires Go 1.23 + protoc)

```bash
make proto   # or: make proto-docker
make tidy
make test
```
