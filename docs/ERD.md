# E-Commerce Entity Relationship Diagram (ERD)

This repository implements a **database-per-service** architecture across two PostgreSQL databases (`catalog_db` and `orders_db`) and one MongoDB database (`notifications_db`), plus Redis for caching and rate limiting.

## Full Implemented ERD

```mermaid
erDiagram
    %% catalog_db (catalog-service)
    CATEGORIES ||--o{ CATEGORIES : parent_of
    CATEGORIES ||--o{ PRODUCTS : groups
    PRODUCTS ||--|{ PRODUCT_VARIANTS : has_sku
    PRODUCT_VARIANTS ||--|| INVENTORIES : tracked_in
    INVENTORIES ||--o{ INVENTORY_MOVEMENTS : logs

    %% orders_db (order-service)
    VOUCHERS ||--o{ VOUCHER_USAGES : applied_in
    ORDERS ||--o| VOUCHER_USAGES : receives_discount
    ORDERS ||--|{ ORDER_ITEMS : contains
    ORDERS ||--o{ ORDER_STATUS_HISTORIES : tracks
    ORDERS ||--o{ PAYMENTS : paid_by
    PAYMENTS ||--o{ REFUNDS : refunded_by
    ORDERS ||--o{ OUTBOX_EVENTS : emits

    CATEGORIES {
        varchar id PK
        varchar parent_id FK
        varchar name
        varchar slug UK
    }

    PRODUCTS {
        varchar id PK
        varchar category_id FK
        varchar name
        varchar slug UK
        text description
        varchar status
        timestamptz created_at
        timestamptz deleted_at
    }

    PRODUCT_VARIANTS {
        varchar id PK
        varchar product_id FK
        varchar sku UK
        jsonb attributes_json
        bigint price_minor
        int weight_grams
        boolean is_active
    }

    INVENTORIES {
        varchar variant_id PK_FK
        int available_qty
        int reserved_qty
        bigint version
        timestamptz updated_at
    }

    INVENTORY_MOVEMENTS {
        varchar id PK
        varchar variant_id FK
        varchar order_id
        varchar movement_type
        int qty_delta
        timestamptz created_at
    }

    VOUCHERS {
        varchar id PK
        varchar code UK
        varchar discount_type
        bigint discount_value
        bigint min_purchase_minor
        bigint max_discount_minor
        int quota
        int used_count
        timestamptz starts_at
        timestamptz expires_at
    }

    VOUCHER_USAGES {
        varchar id PK
        varchar voucher_id FK
        varchar customer_id
        varchar order_id UK_FK
        bigint discount_applied_minor
        timestamptz used_at
    }

    ORDERS {
        varchar id PK
        varchar order_number UK
        varchar customer_id
        varchar customer_email
        varchar idempotency_key UK
        varchar status
        bigint subtotal_minor
        bigint discount_minor
        bigint shipping_fee_minor
        bigint tax_minor
        bigint grand_total_minor
        varchar currency
        varchar voucher_code
        jsonb shipping_address_snapshot
        timestamptz expires_at
        timestamptz created_at
        timestamptz updated_at
    }

    ORDER_ITEMS {
        varchar id PK
        varchar order_id FK
        varchar variant_id
        varchar product_name_snapshot
        varchar sku_snapshot
        bigint unit_price_snapshot
        int quantity
        bigint subtotal_minor
    }

    ORDER_STATUS_HISTORIES {
        varchar id PK
        varchar order_id FK
        varchar from_status
        varchar to_status
        text reason
        varchar changed_by
        timestamptz created_at
    }

    PAYMENTS {
        varchar id PK
        varchar order_id FK
        varchar payment_method
        varchar provider
        varchar provider_ref_id UK
        varchar idempotency_key UK
        bigint amount_minor
        varchar status
        timestamptz paid_at
    }

    REFUNDS {
        varchar id PK
        varchar payment_id FK
        varchar order_id FK
        bigint amount_minor
        text reason
        varchar status
        timestamptz created_at
    }

    OUTBOX_EVENTS {
        varchar id PK
        varchar aggregate_type
        varchar aggregate_id
        varchar routing_key
        jsonb payload
        varchar request_id
        int attempts
        timestamptz published_at
        timestamptz created_at
    }
```

## Real-World E-Commerce Safeguards Implemented

| Edge Case | Solution in This Codebase |
| --- | --- |
| **Overselling / Flash Sale Race Conditions** | Atomic conditional SQL `UPDATE inventories SET available_qty = available_qty - ?, reserved_qty = reserved_qty + ? WHERE variant_id = ? AND available_qty >= ?` + sorted SKU locking to prevent deadlocks |
| **Stock Held by Unpaid Orders** | Split `available_qty` / `reserved_qty` + `orders.expires_at` + background `ExpirationSweeper` calling `ReleaseStock` |
| **Client-Side Price Tampering** | `CreateOrder` accepts only `variant_id` & `quantity`; authoritative prices are fetched from `catalog-service` |
| **Historical Invoice Drift** | Immutable snapshots stored in `orders.shipping_address_snapshot` and `order_items` (`product_name_snapshot`, `sku_snapshot`, `unit_price_snapshot`) |
| **Floating-Point Money Bugs** | All monetary columns use `BIGINT` minor units (`price_minor`, `grand_total_minor`, etc.) |
| **Duplicate Checkouts & Webhooks** | Unique `orders.idempotency_key` (via `Idempotency-Key` header), `payments.idempotency_key`, and `payments.provider_ref_id` |
| **Late Payment After Expiration** | Automatically inserts a `PENDING_REFUND` record in `refunds` and emits `order.late_payment_refund` via outbox |
| **Voucher Quota Abuse** | Atomic `used_count < quota` increment + `UNIQUE(voucher_id, customer_id)` on `voucher_usages` |
| **Dual-Write Message Loss** | **Transactional Outbox** (`outbox_events`) committed inside the same SQL transaction as orders/payments, relayed by `OutboxRelay` to RabbitMQ |
| **Distributed Checkout Failure** | **Saga Compensation**: if `CreateWithOutbox` fails after stock reservation, `order-service` immediately calls `catalog-service.ReleaseStock` |
