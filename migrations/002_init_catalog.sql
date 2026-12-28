-- Reference schema for catalog-service (PostgreSQL: catalog_db)
-- Tables are also auto-migrated on service startup via GORM.

CREATE TABLE IF NOT EXISTS categories (
    id          VARCHAR(36) PRIMARY KEY,
    parent_id   VARCHAR(36) REFERENCES categories(id),
    name        VARCHAR(150) NOT NULL,
    slug        VARCHAR(160) NOT NULL UNIQUE
);

CREATE TABLE IF NOT EXISTS products (
    id          VARCHAR(36) PRIMARY KEY,
    category_id VARCHAR(36) NOT NULL REFERENCES categories(id),
    name        VARCHAR(255) NOT NULL,
    slug        VARCHAR(255) NOT NULL UNIQUE,
    description TEXT,
    status      VARCHAR(32) NOT NULL DEFAULT 'ACTIVE',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at  TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS product_variants (
    id              VARCHAR(36) PRIMARY KEY,
    product_id      VARCHAR(36) NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    sku             VARCHAR(100) NOT NULL UNIQUE,
    attributes_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    price_minor     BIGINT NOT NULL CHECK (price_minor >= 0),
    weight_grams    INTEGER NOT NULL DEFAULT 0 CHECK (weight_grams >= 0),
    is_active       BOOLEAN NOT NULL DEFAULT TRUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS inventories (
    variant_id      VARCHAR(36) PRIMARY KEY REFERENCES product_variants(id) ON DELETE CASCADE,
    available_qty   INTEGER NOT NULL DEFAULT 0 CHECK (available_qty >= 0),
    reserved_qty    INTEGER NOT NULL DEFAULT 0 CHECK (reserved_qty >= 0),
    version         BIGINT NOT NULL DEFAULT 1,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS inventory_movements (
    id              VARCHAR(36) PRIMARY KEY,
    variant_id      VARCHAR(36) NOT NULL REFERENCES product_variants(id),
    order_id        VARCHAR(36),
    movement_type   VARCHAR(32) NOT NULL,
    qty_delta       INTEGER NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_products_category ON products(category_id);
CREATE INDEX IF NOT EXISTS idx_products_deleted_at ON products(deleted_at);
CREATE INDEX IF NOT EXISTS idx_variants_product ON product_variants(product_id);
CREATE INDEX IF NOT EXISTS idx_inventory_movements_variant ON inventory_movements(variant_id, created_at DESC);
-- Guarantees idempotency when ReserveStock / ReleaseStock / CommitStock are retried for the same order.
CREATE UNIQUE INDEX IF NOT EXISTS idx_inv_movements_idempotency
    ON inventory_movements(order_id, variant_id, movement_type)
    WHERE order_id IS NOT NULL AND order_id <> '';
