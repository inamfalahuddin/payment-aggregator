-- 000014 is reserved by docs/superpowers/plans/2026-12-10-broker-message-viewer.md.

-- The vendor's own number for a payment. DOKU QRIS needs it, next to our reference
-- (vendor_ref_id), for status, cancel and refund.
ALTER TABLE transaction.inbound
    ADD COLUMN IF NOT EXISTS vendor_reference_no VARCHAR(64);

-- One row per refund, written before the vendor is called. Its id is the refund number
-- sent to the vendor, so a retry after a timeout cannot pay the customer twice.
--   PENDING  being sent now (or the process died while sending)
--   UNKNOWN  the vendor did not give a clear answer
CREATE TABLE IF NOT EXISTS transaction.refunds (
    id              UUID PRIMARY KEY,
    transaction_id  UUID NOT NULL,
    merchant_id     VARCHAR(32) NOT NULL,
    amount          BIGINT NOT NULL CHECK (amount > 0),
    reason          TEXT NOT NULL DEFAULT '',
    status          VARCHAR(8) NOT NULL CHECK (status IN ('PENDING', 'SUCCESS', 'FAILED', 'UNKNOWN')),
    last_error      TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- At most one undecided refund per payment.
CREATE UNIQUE INDEX IF NOT EXISTS uq_refund_open
    ON transaction.refunds (transaction_id)
    WHERE status IN ('PENDING', 'UNKNOWN');
