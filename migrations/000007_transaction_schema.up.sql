-- Settlement ledger in its own schema.
--   transaction.inbound_entity   one row per payment in public.transactions (money in)
--   transaction.outbound_entity  one row per settlement or disbursement (money out)
--
-- inbound_entity is kept in step by a trigger on public.transactions, so every
-- transaction is recorded no matter which code path writes it, and the payment
-- path itself is unchanged.
CREATE SCHEMA IF NOT EXISTS transaction;

-- Outbound first: inbound_entity.outbound_id references it.
CREATE TABLE IF NOT EXISTS transaction.outbound_entity (
    id                        UUID PRIMARY KEY,
    type                      VARCHAR(16) NOT NULL CHECK (type IN ('SETTLEMENT', 'DISBURSE')),
    merchant_id               VARCHAR(32) NOT NULL,
    vendor_code               VARCHAR(16) NOT NULL REFERENCES public.vendors (code),
    period_date               DATE NOT NULL,
    gross_amount              BIGINT NOT NULL DEFAULT 0,
    fee_amount                BIGINT NOT NULL DEFAULT 0,
    net_amount                BIGINT NOT NULL DEFAULT 0,
    currency                  CHAR(3) NOT NULL DEFAULT 'IDR',
    destination_bank_code     VARCHAR(32),
    destination_account_no    VARCHAR(64),
    destination_account_name  VARCHAR(128),
    status                    VARCHAR(24) NOT NULL
        CHECK (status IN ('PENDING', 'PROCESSING', 'SUCCESS', 'FAILED', 'PENDING_AMBIGUOUS')),
    attempt                   SMALLINT NOT NULL DEFAULT 0,
    vendor_ref_id             VARCHAR(128),
    last_error                TEXT,
    created_at                TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- A re-run of the settlement job cannot create a second settlement for the same day.
    CONSTRAINT uq_outbound_period UNIQUE (type, merchant_id, vendor_code, period_date)
);

CREATE TABLE IF NOT EXISTS transaction.inbound_entity (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    transaction_id      UUID NOT NULL UNIQUE,
    merchant_id         VARCHAR(32) NOT NULL,
    order_id            VARCHAR(64) NOT NULL,
    vendor_code         VARCHAR(16) NOT NULL REFERENCES public.vendors (code),
    payment_channel     VARCHAR(32) NOT NULL,
    -- Mirror of public.transactions.status, whatever it is (PENDING, FAILED, SUCCESS, ...).
    transaction_status  VARCHAR(24) NOT NULL,
    gross_amount        BIGINT NOT NULL,
    fee_amount          BIGINT NOT NULL DEFAULT 0,
    refunded_amount     BIGINT NOT NULL DEFAULT 0,
    net_amount          BIGINT NOT NULL,
    currency            CHAR(3) NOT NULL,
    -- Transaction date in WIB (Asia/Jakarta).
    settlement_date     DATE NOT NULL,
    outbound_id         UUID REFERENCES transaction.outbound_entity (id),
    -- NOT_ELIGIBLE: transaction not successful, so nothing to settle.
    -- PENDING: eligible and waiting for the settlement job.
    -- SETTLED: included in an outbound_entity. Frozen from then on.
    status              VARCHAR(16) NOT NULL DEFAULT 'NOT_ELIGIBLE'
        CHECK (status IN ('NOT_ELIGIBLE', 'PENDING', 'SETTLED')),
    created_at          TIMESTAMPTZ NOT NULL,
    updated_at          TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_inbound_merchant_settlement_date
    ON transaction.inbound_entity (merchant_id, settlement_date);
CREATE INDEX IF NOT EXISTS idx_inbound_pending
    ON transaction.inbound_entity (settlement_date, merchant_id)
    WHERE status = 'PENDING';
CREATE INDEX IF NOT EXISTS idx_inbound_outbound
    ON transaction.inbound_entity (outbound_id)
    WHERE outbound_id IS NOT NULL;

-- A transaction is eligible for settlement once it has succeeded. A refund does
-- not remove it from settlement: the refunded part is taken out of net_amount.
CREATE OR REPLACE FUNCTION transaction.sync_inbound_entity()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    INSERT INTO transaction.inbound_entity AS ie (
        transaction_id, merchant_id, order_id, vendor_code, payment_channel, transaction_status,
        gross_amount, fee_amount, refunded_amount, net_amount, currency,
        settlement_date, status, created_at, updated_at
    ) VALUES (
        NEW.id, NEW.merchant_id, NEW.order_id, NEW.vendor_code, NEW.payment_channel, NEW.status,
        NEW.amount, NEW.fee_amount, NEW.refunded_amount, NEW.amount - NEW.fee_amount - NEW.refunded_amount,
        NEW.currency, (NEW.created_at AT TIME ZONE 'Asia/Jakarta')::date,
        CASE WHEN NEW.status IN ('SUCCESS', 'PARTIALLY_REFUNDED', 'REFUNDED') THEN 'PENDING' ELSE 'NOT_ELIGIBLE' END,
        NEW.created_at, NEW.updated_at
    )
    ON CONFLICT (transaction_id) DO UPDATE SET
        transaction_status = EXCLUDED.transaction_status,
        -- Once SETTLED, the amounts are the snapshot the settlement was built on.
        refunded_amount = CASE WHEN ie.status = 'SETTLED' THEN ie.refunded_amount ELSE EXCLUDED.refunded_amount END,
        net_amount      = CASE WHEN ie.status = 'SETTLED' THEN ie.net_amount      ELSE EXCLUDED.net_amount END,
        status = CASE
            WHEN ie.status = 'SETTLED' THEN 'SETTLED'
            WHEN EXCLUDED.transaction_status IN ('SUCCESS', 'PARTIALLY_REFUNDED', 'REFUNDED') THEN 'PENDING'
            ELSE 'NOT_ELIGIBLE'
        END,
        updated_at = EXCLUDED.updated_at;
    RETURN NULL;
END;
$$;

CREATE TRIGGER trg_sync_inbound_entity
    AFTER INSERT OR UPDATE ON public.transactions
    FOR EACH ROW EXECUTE FUNCTION transaction.sync_inbound_entity();

-- Transactions that already exist are backfilled, so the ledger starts complete.
INSERT INTO transaction.inbound_entity (
    transaction_id, merchant_id, order_id, vendor_code, payment_channel, transaction_status,
    gross_amount, fee_amount, refunded_amount, net_amount, currency,
    settlement_date, status, created_at, updated_at
)
SELECT
    t.id, t.merchant_id, t.order_id, t.vendor_code, t.payment_channel, t.status,
    t.amount, t.fee_amount, t.refunded_amount, t.amount - t.fee_amount - t.refunded_amount, t.currency,
    (t.created_at AT TIME ZONE 'Asia/Jakarta')::date,
    CASE WHEN t.status IN ('SUCCESS', 'PARTIALLY_REFUNDED', 'REFUNDED') THEN 'PENDING' ELSE 'NOT_ELIGIBLE' END,
    t.created_at, t.updated_at
FROM public.transactions t
ON CONFLICT (transaction_id) DO NOTHING;
