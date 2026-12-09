-- Summaries and logs that read from the transaction schema.
--   summary.settle_histories   one row per status change of a settlement or disbursement
--   summary.balance_ledger     one row per credit or debit to a merchant's balance
--   summary.mv_monthly_settlement  monthly totals (moved from public; name kept so the refresh job still matches)

CREATE SCHEMA IF NOT EXISTS summary;

CREATE TABLE IF NOT EXISTS summary.settle_histories (
    id             BIGSERIAL PRIMARY KEY,
    outbound_id    UUID NOT NULL REFERENCES transaction.outbound (id),
    from_status    VARCHAR(24) NOT NULL DEFAULT '',
    to_status      VARCHAR(24) NOT NULL
        CHECK (to_status IN ('PENDING', 'PROCESSING', 'SUCCESS', 'FAILED', 'PENDING_AMBIGUOUS')),
    attempt        SMALLINT NOT NULL DEFAULT 0,
    vendor_ref_id  VARCHAR(128) NOT NULL DEFAULT '',
    last_error     TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_settle_histories_outbound
    ON summary.settle_histories (outbound_id, id);

CREATE TABLE IF NOT EXISTS summary.balance_ledger (
    id              BIGSERIAL PRIMARY KEY,
    merchant_id     VARCHAR(32) NOT NULL REFERENCES merchants.accounts (id),
    direction       VARCHAR(8) NOT NULL CHECK (direction IN ('CREDIT', 'DEBIT')),
    bucket          VARCHAR(8) NOT NULL CHECK (bucket IN ('ACTIVE', 'SETTLE')),
    amount          BIGINT NOT NULL CHECK (amount > 0),
    balance_after   BIGINT NOT NULL CHECK (balance_after >= 0),
    reference_type  VARCHAR(32) NOT NULL DEFAULT '',
    reference_id    VARCHAR(64) NOT NULL DEFAULT '',
    description     TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_balance_ledger_merchant
    ON summary.balance_ledger (merchant_id, id);

ALTER MATERIALIZED VIEW public.mv_monthly_settlement SET SCHEMA summary;
