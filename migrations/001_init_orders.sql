-- Full schema for order-service (PostgreSQL: orders_db)
-- All monetary amounts use BIGINT in minor units (e.g., IDR whole rupiah or USD cents) to avoid floating-point errors.

CREATE TABLE IF NOT EXISTS vouchers (
    id                  VARCHAR(36) PRIMARY KEY,
    code                VARCHAR(64) NOT NULL UNIQUE,
    discount_type       VARCHAR(16) NOT NULL CHECK (discount_type IN ('PERCENT', 'FIXED')),
    discount_value      BIGINT NOT NULL CHECK (discount_value > 0),
    min_purchase_minor  BIGINT NOT NULL DEFAULT 0 CHECK (min_purchase_minor >= 0),
    max_discount_minor  BIGINT NOT NULL DEFAULT 0 CHECK (max_discount_minor >= 0),
    quota               INTEGER NOT NULL CHECK (quota > 0),
    used_count          INTEGER NOT NULL DEFAULT 0 CHECK (used_count >= 0),
    starts_at           TIMESTAMPTZ NOT NULL,
    expires_at          TIMESTAMPTZ NOT NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS orders (
    id                          VARCHAR(36) PRIMARY KEY,
    order_number                VARCHAR(40) NOT NULL UNIQUE,
    customer_id                 VARCHAR(100) NOT NULL,
    customer_email              VARCHAR(255) NOT NULL,
    idempotency_key             VARCHAR(128) UNIQUE,
    status                      VARCHAR(32) NOT NULL DEFAULT 'PENDING_PAYMENT',
    subtotal_minor              BIGINT NOT NULL DEFAULT 0,
    discount_minor              BIGINT NOT NULL DEFAULT 0,
    shipping_fee_minor          BIGINT NOT NULL DEFAULT 0,
    tax_minor                   BIGINT NOT NULL DEFAULT 0,
    grand_total_minor           BIGINT NOT NULL DEFAULT 0,
    currency                    VARCHAR(8) NOT NULL DEFAULT 'IDR',
    voucher_code                VARCHAR(64),
    shipping_address_snapshot   JSONB NOT NULL DEFAULT '{}'::jsonb,
    expires_at                  TIMESTAMPTZ NOT NULL,
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS order_items (
    id                      VARCHAR(36) PRIMARY KEY,
    order_id                VARCHAR(36) NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    variant_id              VARCHAR(36) NOT NULL,
    product_name_snapshot   VARCHAR(255) NOT NULL,
    sku_snapshot            VARCHAR(100) NOT NULL,
    unit_price_snapshot     BIGINT NOT NULL CHECK (unit_price_snapshot >= 0),
    quantity                INTEGER NOT NULL CHECK (quantity > 0),
    subtotal_minor          BIGINT NOT NULL CHECK (subtotal_minor >= 0)
);

CREATE TABLE IF NOT EXISTS order_status_histories (
    id              VARCHAR(36) PRIMARY KEY,
    order_id        VARCHAR(36) NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    from_status     VARCHAR(32),
    to_status       VARCHAR(32) NOT NULL,
    reason          TEXT,
    changed_by      VARCHAR(100) NOT NULL DEFAULT 'system',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS voucher_usages (
    id                      VARCHAR(36) PRIMARY KEY,
    voucher_id              VARCHAR(36) NOT NULL REFERENCES vouchers(id),
    customer_id             VARCHAR(100) NOT NULL,
    order_id                VARCHAR(36) NOT NULL UNIQUE REFERENCES orders(id) ON DELETE CASCADE,
    discount_applied_minor  BIGINT NOT NULL CHECK (discount_applied_minor >= 0),
    used_at                 TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (voucher_id, customer_id)
);

CREATE TABLE IF NOT EXISTS payments (
    id                  VARCHAR(36) PRIMARY KEY,
    order_id            VARCHAR(36) NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    payment_method      VARCHAR(50) NOT NULL,
    provider            VARCHAR(50) NOT NULL,
    provider_ref_id     VARCHAR(128) NOT NULL UNIQUE,
    idempotency_key     VARCHAR(128) NOT NULL UNIQUE,
    amount_minor        BIGINT NOT NULL CHECK (amount_minor >= 0),
    status              VARCHAR(32) NOT NULL,
    paid_at             TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS refunds (
    id              VARCHAR(36) PRIMARY KEY,
    payment_id      VARCHAR(36) NOT NULL REFERENCES payments(id),
    order_id        VARCHAR(36) NOT NULL REFERENCES orders(id),
    amount_minor    BIGINT NOT NULL CHECK (amount_minor >= 0),
    reason          TEXT NOT NULL,
    status          VARCHAR(32) NOT NULL DEFAULT 'PENDING_REFUND',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS outbox_events (
    id              VARCHAR(36) PRIMARY KEY,
    aggregate_type  VARCHAR(50) NOT NULL,
    aggregate_id    VARCHAR(36) NOT NULL,
    routing_key     VARCHAR(100) NOT NULL,
    payload         JSONB NOT NULL,
    request_id      VARCHAR(100),
    attempts        INTEGER NOT NULL DEFAULT 0,
    published_at    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_orders_customer_created ON orders(customer_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_orders_status_expires ON orders(status, expires_at);
CREATE INDEX IF NOT EXISTS idx_order_items_order_id ON order_items(order_id);
CREATE INDEX IF NOT EXISTS idx_order_status_histories_order_id ON order_status_histories(order_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_payments_order_id ON payments(order_id);
CREATE INDEX IF NOT EXISTS idx_refunds_order_id ON refunds(order_id);
CREATE INDEX IF NOT EXISTS idx_outbox_unpublished ON outbox_events(created_at ASC) WHERE published_at IS NULL;
