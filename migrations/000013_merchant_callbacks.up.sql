-- Merchant callbacks: every payment (inbound) and settlement/disbursement (outbound)
-- records the callback address it notifies, and each status change queues a notification.
--
--   transaction.inbound.callback_url / transaction.outbound.callback_url
--                                    snapshot of the address at insert: the merchant-supplied
--                                    callback_url, or the merchant's default webhook_url.
--   transaction.merchant_callbacks   one row per notification (event). Queued by triggers in
--                                    the same transaction as the status change, delivered by the worker.
--   transaction.merchant_callback_attempts  one row per HTTP try of a notification.

-- 1. Callback address on both money tables.
ALTER TABLE transaction.inbound
    ADD COLUMN IF NOT EXISTS callback_url TEXT;
ALTER TABLE transaction.outbound
    ADD COLUMN IF NOT EXISTS callback_url TEXT;

-- 2. Back-fill existing rows from the merchant's current default. Done before the
--    enqueue triggers exist, so history does not generate notifications.
UPDATE transaction.inbound t
SET callback_url = a.webhook_url
FROM merchants.accounts a
WHERE a.id = t.merchant_id
  AND t.callback_url IS NULL
  AND a.webhook_url IS NOT NULL AND a.webhook_url <> '';

UPDATE transaction.outbound o
SET callback_url = a.webhook_url
FROM merchants.accounts a
WHERE a.id = o.merchant_id
  AND o.callback_url IS NULL
  AND a.webhook_url IS NOT NULL AND a.webhook_url <> '';

-- 3. Fill the default on insert when the writer left it empty. Covers every writer,
--    including the settlement job, which does not exist in Go yet.
CREATE OR REPLACE FUNCTION transaction.fill_callback_url()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.callback_url IS NULL OR NEW.callback_url = '' THEN
        SELECT NULLIF(a.webhook_url, '') INTO NEW.callback_url
        FROM merchants.accounts a
        WHERE a.id = NEW.merchant_id;
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER trg_inbound_fill_callback_url
    BEFORE INSERT ON transaction.inbound
    FOR EACH ROW EXECUTE FUNCTION transaction.fill_callback_url();

CREATE TRIGGER trg_outbound_fill_callback_url
    BEFORE INSERT ON transaction.outbound
    FOR EACH ROW EXECUTE FUNCTION transaction.fill_callback_url();

-- 4. Notification jobs, one per event.
CREATE TABLE IF NOT EXISTS transaction.merchant_callbacks (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    direction               VARCHAR(8) NOT NULL CHECK (direction IN ('INBOUND', 'OUTBOUND')),
    transaction_id          UUID NOT NULL,
    -- Inbound only: lets a lookup hit the right partition of transaction.inbound.
    transaction_created_at  TIMESTAMPTZ,
    merchant_id             VARCHAR(32) NOT NULL,
    -- Dedup key: the status, or PARTIALLY_REFUNDED:<refunded_amount>, or MANUAL:<uuid>.
    event_key               VARCHAR(64) NOT NULL,
    status_at_event         VARCHAR(24) NOT NULL,
    callback_url            TEXT NOT NULL,
    trigger                 VARCHAR(8) NOT NULL CHECK (trigger IN ('AUTO', 'MANUAL')),
    actor                   TEXT,
    state                   VARCHAR(12) NOT NULL DEFAULT 'PENDING'
        CHECK (state IN ('PENDING', 'SENDING', 'SENT', 'FAILED', 'SUPERSEDED')),
    attempt_count           SMALLINT NOT NULL DEFAULT 0,
    max_attempts            SMALLINT NOT NULL CHECK (max_attempts >= 1),
    next_attempt_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    locked_until            TIMESTAMPTZ,
    last_http_status        INT,
    last_error              TEXT,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_merchant_callback_event UNIQUE (direction, transaction_id, event_key)
);

-- At most one send in flight per transaction (manual Notify concurrency guard).
CREATE UNIQUE INDEX IF NOT EXISTS uq_merchant_callback_sending
    ON transaction.merchant_callbacks (direction, transaction_id)
    WHERE state = 'SENDING';

-- Worker claim: due PENDING jobs.
CREATE INDEX IF NOT EXISTS idx_merchant_callback_due
    ON transaction.merchant_callbacks (next_attempt_at)
    WHERE state = 'PENDING';

-- History and latest-result lookups.
CREATE INDEX IF NOT EXISTS idx_merchant_callback_history
    ON transaction.merchant_callbacks (direction, transaction_id, created_at DESC);

-- 5. Attempts, one row per HTTP try.
CREATE TABLE IF NOT EXISTS transaction.merchant_callback_attempts (
    id              BIGSERIAL PRIMARY KEY,
    callback_id     UUID NOT NULL REFERENCES transaction.merchant_callbacks (id) ON DELETE CASCADE,
    attempt_no      SMALLINT NOT NULL,
    url             TEXT NOT NULL,
    request_body    TEXT NOT NULL,
    http_status     INT,
    response_body   TEXT,
    error           TEXT,
    duration_ms     INT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_merchant_callback_attempts
    ON transaction.merchant_callback_attempts (callback_id, attempt_no);

-- 6. Enqueue triggers. Written in the same transaction as the status change, so a
--    change is never recorded without its notification job.
--    Inbound: notifiable statuses; a new partial refund amount is its own event.
CREATE OR REPLACE FUNCTION transaction.enqueue_inbound_callback()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
    v_event TEXT;
BEGIN
    IF NEW.callback_url IS NULL OR NEW.callback_url = '' THEN
        RETURN NULL;
    END IF;
    IF NEW.status NOT IN ('SUCCESS', 'FAILED', 'EXPIRED', 'CANCELLED', 'PARTIALLY_REFUNDED', 'REFUNDED') THEN
        RETURN NULL;
    END IF;
    IF TG_OP = 'UPDATE'
       AND NEW.status IS NOT DISTINCT FROM OLD.status
       AND NEW.refunded_amount IS NOT DISTINCT FROM OLD.refunded_amount THEN
        RETURN NULL;
    END IF;

    v_event := CASE
        WHEN NEW.status = 'PARTIALLY_REFUNDED' THEN 'PARTIALLY_REFUNDED:' || NEW.refunded_amount::text
        ELSE NEW.status
    END;

    INSERT INTO transaction.merchant_callbacks (
        direction, transaction_id, transaction_created_at, merchant_id,
        event_key, status_at_event, callback_url, trigger, state, max_attempts, next_attempt_at
    ) VALUES (
        'INBOUND', NEW.id, NEW.created_at, NEW.merchant_id,
        v_event, NEW.status, NEW.callback_url, 'AUTO', 'PENDING', 6, NOW()
    )
    ON CONFLICT (direction, transaction_id, event_key) DO NOTHING;
    RETURN NULL;
END;
$$;

CREATE TRIGGER trg_inbound_enqueue_callback
    AFTER INSERT OR UPDATE OF status, refunded_amount ON transaction.inbound
    FOR EACH ROW EXECUTE FUNCTION transaction.enqueue_inbound_callback();

-- Outbound: SUCCESS and FAILED only.
CREATE OR REPLACE FUNCTION transaction.enqueue_outbound_callback()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.callback_url IS NULL OR NEW.callback_url = '' THEN
        RETURN NULL;
    END IF;
    IF NEW.status NOT IN ('SUCCESS', 'FAILED') THEN
        RETURN NULL;
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.status IS NOT DISTINCT FROM OLD.status THEN
        RETURN NULL;
    END IF;

    INSERT INTO transaction.merchant_callbacks (
        direction, transaction_id, transaction_created_at, merchant_id,
        event_key, status_at_event, callback_url, trigger, state, max_attempts, next_attempt_at
    ) VALUES (
        'OUTBOUND', NEW.id, NULL, NEW.merchant_id,
        NEW.status, NEW.status, NEW.callback_url, 'AUTO', 'PENDING', 6, NOW()
    )
    ON CONFLICT (direction, transaction_id, event_key) DO NOTHING;
    RETURN NULL;
END;
$$;

CREATE TRIGGER trg_outbound_enqueue_callback
    AFTER INSERT OR UPDATE OF status ON transaction.outbound
    FOR EACH ROW EXECUTE FUNCTION transaction.enqueue_outbound_callback();
