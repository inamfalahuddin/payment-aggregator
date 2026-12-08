CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE IF NOT EXISTS merchants (
    id                  VARCHAR(32) PRIMARY KEY,
    name                VARCHAR(128) NOT NULL,
    api_key             VARCHAR(64) NOT NULL UNIQUE,
    hmac_secret_enc     BYTEA NOT NULL,
    webhook_url         TEXT,
    webhook_secret_enc  BYTEA,
    status              VARCHAR(16) NOT NULL DEFAULT 'ACTIVE',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS transactions (
    id                  UUID NOT NULL,
    merchant_id         VARCHAR(32) NOT NULL,
    order_id            VARCHAR(64) NOT NULL,
    idempotency_key     VARCHAR(128) NOT NULL,
    vendor_code         VARCHAR(16) NOT NULL,
    vendor_ref_id       VARCHAR(128),
    payment_channel     VARCHAR(32) NOT NULL,
    amount              BIGINT NOT NULL CHECK (amount > 0),
    fee_amount          BIGINT NOT NULL DEFAULT 0 CHECK (fee_amount >= 0),
    refunded_amount     BIGINT NOT NULL DEFAULT 0 CHECK (refunded_amount >= 0),
    currency            CHAR(3) NOT NULL DEFAULT 'IDR',
    status              VARCHAR(24) NOT NULL,
    payment_code        TEXT,
    expires_at          TIMESTAMPTZ,
    paid_at             TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (id, created_at)
) PARTITION BY RANGE (created_at);

CREATE TABLE IF NOT EXISTS transactions_default PARTITION OF transactions DEFAULT;
CREATE TABLE IF NOT EXISTS transactions_2026_12 PARTITION OF transactions
    FOR VALUES FROM ('2026-12-01 00:00:00+00') TO ('2027-01-01 00:00:00+00');
CREATE TABLE IF NOT EXISTS transactions_2027_01 PARTITION OF transactions
    FOR VALUES FROM ('2027-01-01 00:00:00+00') TO ('2027-02-01 00:00:00+00');

CREATE TABLE IF NOT EXISTS idempotency_records (
    merchant_id         VARCHAR(32) NOT NULL,
    idempotency_key     VARCHAR(128) NOT NULL,
    request_hash        CHAR(64) NOT NULL,
    status_code         INT NOT NULL,
    response_body       JSONB NOT NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (merchant_id, idempotency_key)
);

CREATE TABLE IF NOT EXISTS outbox_events (
    id                  UUID PRIMARY KEY,
    aggregate_type      VARCHAR(32) NOT NULL,
    aggregate_id        UUID NOT NULL,
    event_type          VARCHAR(64) NOT NULL,
    payload             JSONB NOT NULL,
    status              VARCHAR(16) NOT NULL DEFAULT 'PENDING',
    retry_count         INT NOT NULL DEFAULT 0,
    next_retry_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
