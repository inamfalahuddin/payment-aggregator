-- Reverses 000009: restores public.transactions and the mirror transaction.inbound_entity
-- exactly as 000007 left them.

DROP TRIGGER IF EXISTS trg_inbound_settlement_fields ON transaction.inbound;
DROP FUNCTION IF EXISTS transaction.inbound_settlement_fields();

ALTER TABLE transaction.outbound RENAME TO outbound_entity;

DROP INDEX IF EXISTS transaction.idx_inbound_merchant_settlement_date;
DROP INDEX IF EXISTS transaction.idx_inbound_pending;
DROP INDEX IF EXISTS transaction.idx_inbound_outbound;

-- Rebuild the mirror from the payment rows, carrying the settlement fields over.
CREATE TABLE transaction.inbound_entity (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    transaction_id      UUID NOT NULL UNIQUE,
    merchant_id         VARCHAR(32) NOT NULL,
    order_id            VARCHAR(64) NOT NULL,
    vendor_code         VARCHAR(16) NOT NULL REFERENCES public.vendors (code),
    payment_channel     VARCHAR(32) NOT NULL,
    transaction_status  VARCHAR(24) NOT NULL,
    gross_amount        BIGINT NOT NULL,
    fee_amount          BIGINT NOT NULL DEFAULT 0,
    refunded_amount     BIGINT NOT NULL DEFAULT 0,
    net_amount          BIGINT NOT NULL,
    currency            CHAR(3) NOT NULL,
    settlement_date     DATE NOT NULL,
    outbound_id         UUID REFERENCES transaction.outbound_entity (id),
    status              VARCHAR(16) NOT NULL DEFAULT 'NOT_ELIGIBLE'
        CHECK (status IN ('NOT_ELIGIBLE', 'PENDING', 'SETTLED')),
    created_at          TIMESTAMPTZ NOT NULL,
    updated_at          TIMESTAMPTZ NOT NULL
);

INSERT INTO transaction.inbound_entity (
    transaction_id, merchant_id, order_id, vendor_code, payment_channel, transaction_status,
    gross_amount, fee_amount, refunded_amount, net_amount, currency,
    settlement_date, outbound_id, status, created_at, updated_at
)
SELECT
    id, merchant_id, order_id, vendor_code, payment_channel, status,
    amount, fee_amount, refunded_amount, net_amount, currency,
    settlement_date, NULL::uuid, settlement_status, created_at, updated_at
FROM transaction.inbound;

-- outbound_id was removed by 000009 (replaced by settled_at and settled_task_id), so the
-- link from a payment to its settlement cannot be restored: the mirror gets NULL.
ALTER TABLE transaction.inbound
    DROP COLUMN IF EXISTS settlement_status,
    DROP COLUMN IF EXISTS settlement_date,
    DROP COLUMN IF EXISTS net_amount,
    DROP COLUMN IF EXISTS settled_at,
    DROP COLUMN IF EXISTS settled_task_id;

CREATE INDEX idx_inbound_merchant_settlement_date
    ON transaction.inbound_entity (merchant_id, settlement_date);
CREATE INDEX idx_inbound_pending
    ON transaction.inbound_entity (settlement_date, merchant_id)
    WHERE status = 'PENDING';
CREATE INDEX idx_inbound_outbound
    ON transaction.inbound_entity (outbound_id)
    WHERE outbound_id IS NOT NULL;

-- Move the payment table back to public under its old name.
ALTER TABLE transaction.inbound RENAME TO transactions;

DO $$
DECLARE
    p RECORD;
BEGIN
    FOR p IN
        SELECT c.relname
        FROM pg_inherits i
        JOIN pg_class c ON c.oid = i.inhrelid
        WHERE i.inhparent = 'transaction.transactions'::regclass
    LOOP
        EXECUTE format('ALTER TABLE transaction.%I SET SCHEMA public', p.relname);
        IF left(p.relname, 8) = 'inbound_' THEN
            EXECUTE format('ALTER TABLE public.%I RENAME TO %I', p.relname, 'transactions_' || substr(p.relname, 9));
        END IF;
    END LOOP;
END $$;

ALTER TABLE transaction.transactions SET SCHEMA public;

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
