-- Payments and money-out move into the transaction schema:
--   transaction.inbound   every payment (money in). This is the source of truth,
--                         and it also carries the settlement fields that used to
--                         live in the mirror table transaction.inbound_entity.
--   transaction.outbound  settlements and disbursements (money out). Was outbound_entity.
--
-- public.transactions no longer exists after this migration. Its partitions
-- move with it and are renamed transactions_* -> inbound_*.

-- 1. The mirror trigger reads public.transactions. Remove it before the table moves,
--    so the backfill below does not fire it.
DROP TRIGGER IF EXISTS trg_sync_inbound_entity ON public.transactions;

-- 2. Money out.
ALTER TABLE transaction.outbound_entity RENAME TO outbound;

-- 3. Move the payment table and rename it.
ALTER TABLE public.transactions SET SCHEMA transaction;
ALTER TABLE transaction.transactions RENAME TO inbound;

-- 4. Partitions: move any left in public, and rename the ones named after the old table.
DO $$
DECLARE
    p RECORD;
BEGIN
    FOR p IN
        SELECT c.relname, n.nspname AS schema_name
        FROM pg_inherits i
        JOIN pg_class c ON c.oid = i.inhrelid
        JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE i.inhparent = 'transaction.inbound'::regclass
    LOOP
        IF p.schema_name <> 'transaction' THEN
            EXECUTE format('ALTER TABLE %I.%I SET SCHEMA transaction', p.schema_name, p.relname);
        END IF;
        IF left(p.relname, 13) = 'transactions_' THEN
            EXECUTE format('ALTER TABLE transaction.%I RENAME TO %I', p.relname, 'inbound_' || substr(p.relname, 14));
        END IF;
    END LOOP;
END $$;

-- 5. Settlement fields, previously on the mirror table.
ALTER TABLE transaction.inbound
    ADD COLUMN IF NOT EXISTS settlement_status VARCHAR(16) NOT NULL DEFAULT 'NOT_ELIGIBLE'
        CHECK (settlement_status IN ('NOT_ELIGIBLE', 'PENDING', 'SETTLED')),
    ADD COLUMN IF NOT EXISTS settlement_date DATE,
    ADD COLUMN IF NOT EXISTS net_amount BIGINT,
    ADD COLUMN IF NOT EXISTS settled_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS settled_task_id VARCHAR(64);

-- 6. Copy the values from the mirror. SETTLED rows keep the snapshot they were settled with.
--    settled_at and settled_task_id are not in the mirror, so rows settled before this
--    migration keep them NULL.
UPDATE transaction.inbound i
SET settlement_status = ie.status,
    settlement_date  = ie.settlement_date,
    net_amount       = ie.net_amount
FROM transaction.inbound_entity ie
WHERE ie.transaction_id = i.id
  AND ie.created_at = i.created_at;

-- 7. Rows the mirror did not have (none expected): compute them the same way the trigger does.
UPDATE transaction.inbound
SET settlement_date = (created_at AT TIME ZONE 'Asia/Jakarta')::date,
    net_amount      = amount - fee_amount - refunded_amount,
    settlement_status = CASE WHEN status IN ('SUCCESS', 'PARTIALLY_REFUNDED', 'REFUNDED') THEN 'PENDING' ELSE 'NOT_ELIGIBLE' END
WHERE settlement_date IS NULL;

-- 8. The mirror is no longer needed.
DROP TABLE IF EXISTS transaction.inbound_entity;
DROP FUNCTION IF EXISTS transaction.sync_inbound_entity();

-- 9. Indexes the settlement job uses, on the new home of the columns.
CREATE INDEX IF NOT EXISTS idx_inbound_merchant_settlement_date
    ON transaction.inbound (merchant_id, settlement_date);
CREATE INDEX IF NOT EXISTS idx_inbound_pending
    ON transaction.inbound (settlement_date, merchant_id)
    WHERE settlement_status = 'PENDING';
-- 10. Settlement fields are computed on insert, and again when a payment amount or
--     status changes. A settled row is frozen: its amounts are the snapshot the
--     settlement was built on. Refunds still change refunded_amount on the payment
--     itself, but not the settled net_amount. Any other update (for example the
--     settlement job setting settlement_status) is left exactly as written.
CREATE OR REPLACE FUNCTION transaction.inbound_settlement_fields()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.settlement_status = 'SETTLED' THEN
            NEW.settlement_status := OLD.settlement_status;
            NEW.settlement_date  := OLD.settlement_date;
            NEW.net_amount       := OLD.net_amount;
            NEW.settled_at       := OLD.settled_at;
            NEW.settled_task_id  := OLD.settled_task_id;
            RETURN NEW;
        END IF;

        IF NEW.status IS NOT DISTINCT FROM OLD.status
           AND NEW.amount IS NOT DISTINCT FROM OLD.amount
           AND NEW.fee_amount IS NOT DISTINCT FROM OLD.fee_amount
           AND NEW.refunded_amount IS NOT DISTINCT FROM OLD.refunded_amount
           AND NEW.created_at IS NOT DISTINCT FROM OLD.created_at THEN
            RETURN NEW;
        END IF;
    END IF;

    -- Transaction date in WIB (Asia/Jakarta).
    NEW.settlement_date := (NEW.created_at AT TIME ZONE 'Asia/Jakarta')::date;
    NEW.net_amount := NEW.amount - NEW.fee_amount - NEW.refunded_amount;
    NEW.settlement_status := CASE
        WHEN NEW.status IN ('SUCCESS', 'PARTIALLY_REFUNDED', 'REFUNDED') THEN 'PENDING'
        ELSE 'NOT_ELIGIBLE'
    END;
    RETURN NEW;
END;
$$;

CREATE TRIGGER trg_inbound_settlement_fields
    BEFORE INSERT OR UPDATE ON transaction.inbound
    FOR EACH ROW EXECUTE FUNCTION transaction.inbound_settlement_fields();
