-- Merchant accounts and their balances, in their own schema.
--   merchants.accounts          the merchant itself (was public.merchants)
--   merchants.balances          active and settle balance per merchant, never negative
--   merchants.payment_networks  which vendor or channel a merchant pays through
--
-- A channel_code of '' means "every channel of this vendor".

CREATE SCHEMA IF NOT EXISTS merchants;

ALTER TABLE public.merchants SET SCHEMA merchants;
ALTER TABLE merchants.merchants RENAME TO accounts;

CREATE TABLE IF NOT EXISTS merchants.balances (
    merchant_id     VARCHAR(32) PRIMARY KEY REFERENCES merchants.accounts (id),
    currency        CHAR(3) NOT NULL DEFAULT 'IDR',
    active_balance  BIGINT NOT NULL DEFAULT 0 CHECK (active_balance >= 0),
    settle_balance  BIGINT NOT NULL DEFAULT 0 CHECK (settle_balance >= 0),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO merchants.balances (merchant_id)
SELECT id FROM merchants.accounts
ON CONFLICT (merchant_id) DO NOTHING;

CREATE TABLE IF NOT EXISTS merchants.payment_networks (
    merchant_id   VARCHAR(32) NOT NULL REFERENCES merchants.accounts (id),
    vendor_code   VARCHAR(16) NOT NULL REFERENCES public.vendors (code),
    channel_code  VARCHAR(32) NOT NULL DEFAULT '',
    enabled       BOOLEAN NOT NULL DEFAULT TRUE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (merchant_id, vendor_code, channel_code)
);

-- Record the networks each merchant has already used. Orphan merchant_ids in the
-- payment table (no row in accounts) are skipped, because the foreign key would reject them.
INSERT INTO merchants.payment_networks (merchant_id, vendor_code, channel_code)
SELECT DISTINCT i.merchant_id, i.vendor_code, i.payment_channel
FROM transaction.inbound i
JOIN merchants.accounts a ON a.id = i.merchant_id
ON CONFLICT DO NOTHING;
