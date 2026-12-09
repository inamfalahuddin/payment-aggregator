-- One schema per payment vendor, named vendor_<code> so all vendor schemas sort together:
--   vendor_xendit, vendor_doku, vendor_midtrans, vendor_manjo
-- (The pg_ prefix cannot be used: PostgreSQL reserves it for system schemas.)
--
-- Each vendor schema holds three log tables:
--   logs_transaction  every call we make to the vendor: request, response, curl
--   logs_callback     every callback the vendor sent us, accepted or rejected
--   logs_beneficiary  account names already checked, so they are not checked again
--
-- VendorCallLogRepository.EnsureSchema runs the same DDL at API startup, so this
-- file makes a fresh database match. A schema created by an earlier release (named
-- xendit, with a table transaction_logs) is renamed in place, so its rows are kept.

DO $$
DECLARE
    v      TEXT;
    old_s  TEXT;
    new_s  TEXT;
BEGIN
    FOREACH v IN ARRAY ARRAY['xendit', 'doku', 'midtrans', 'manjo'] LOOP
        old_s := v;
        new_s := 'vendor_' || v;

        -- Earlier releases named the schema after the vendor alone.
        IF EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = old_s)
           AND NOT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = new_s) THEN
            EXECUTE format('ALTER SCHEMA %I RENAME TO %I', old_s, new_s);
        END IF;

        EXECUTE format('CREATE SCHEMA IF NOT EXISTS %I', new_s);

        IF to_regclass(format('%I.transaction_logs', new_s)) IS NOT NULL
           AND to_regclass(format('%I.logs_transaction', new_s)) IS NULL THEN
            EXECUTE format('ALTER TABLE %I.transaction_logs RENAME TO logs_transaction', new_s);
            EXECUTE format('ALTER INDEX IF EXISTS %I.idx_%s_tl_transaction RENAME TO idx_%s_lt_transaction', new_s, v, v);
            EXECUTE format('ALTER INDEX IF EXISTS %I.idx_%s_tl_order RENAME TO idx_%s_lt_order', new_s, v, v);
            EXECUTE format('ALTER INDEX IF EXISTS %I.idx_%s_tl_status_created RENAME TO idx_%s_lt_status_created', new_s, v, v);
        END IF;

        EXECUTE format($ddl$
            CREATE TABLE IF NOT EXISTS %1$I.logs_transaction (
                id              BIGSERIAL PRIMARY KEY,
                transaction_id  UUID NOT NULL,
                order_id        VARCHAR(64) NOT NULL,
                operation       VARCHAR(32) NOT NULL,
                attempt         SMALLINT NOT NULL CHECK (attempt >= 1),
                status          VARCHAR(16) NOT NULL CHECK (status IN ('SUCCESS', 'FAILED')),
                vendor_ref_id   VARCHAR(128) NOT NULL DEFAULT '',
                channel         VARCHAR(32) NOT NULL,
                amount          BIGINT NOT NULL,
                currency        CHAR(3) NOT NULL,
                http_status     INTEGER NOT NULL DEFAULT 0,
                error_message   TEXT NOT NULL DEFAULT '',
                retryable       BOOLEAN NOT NULL DEFAULT FALSE,
                latency_ms      DOUBLE PRECISION NOT NULL,
                created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
                request_method  VARCHAR(10) NOT NULL DEFAULT '',
                request_url     TEXT NOT NULL DEFAULT '',
                request_headers JSONB NOT NULL DEFAULT '[]',
                request_body    BYTEA NOT NULL DEFAULT ''::bytea,
                response_headers JSONB NOT NULL DEFAULT '[]',
                response_body   BYTEA NOT NULL DEFAULT ''::bytea,
                curl_command    TEXT NOT NULL DEFAULT ''
            )$ddl$, new_s);

        EXECUTE format($ddl$
            CREATE TABLE IF NOT EXISTS %1$I.logs_callback (
                id               BIGSERIAL PRIMARY KEY,
                vendor_ref_id    VARCHAR(128) NOT NULL DEFAULT '',
                event_status     VARCHAR(24) NOT NULL DEFAULT '',
                accepted         BOOLEAN NOT NULL,
                http_status      INTEGER NOT NULL,
                error_code       VARCHAR(64) NOT NULL DEFAULT '',
                error_message    TEXT NOT NULL DEFAULT '',
                request_method   VARCHAR(10) NOT NULL DEFAULT '',
                request_url      TEXT NOT NULL DEFAULT '',
                request_headers  JSONB NOT NULL DEFAULT '[]',
                request_body     BYTEA NOT NULL DEFAULT ''::bytea,
                response_headers JSONB NOT NULL DEFAULT '[]',
                response_body    BYTEA NOT NULL DEFAULT ''::bytea,
                curl_command     TEXT NOT NULL DEFAULT '',
                created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
            )$ddl$, new_s);

        EXECUTE format($ddl$
            CREATE TABLE IF NOT EXISTS %1$I.logs_beneficiary (
                id           BIGSERIAL PRIMARY KEY,
                method       VARCHAR(16) NOT NULL CHECK (method IN ('BANK_TRANSFER', 'EWALLET')),
                bank_code    VARCHAR(32) NOT NULL,
                account_no   VARCHAR(64) NOT NULL DEFAULT '',
                phone_no     VARCHAR(20) NOT NULL DEFAULT '',
                account_name VARCHAR(128) NOT NULL,
                checked_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
                created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
                CONSTRAINT uq_%2$s_beneficiary UNIQUE (method, bank_code, account_no, phone_no),
                CONSTRAINT chk_%2$s_beneficiary_identity CHECK (
                    (method = 'BANK_TRANSFER' AND account_no <> '' AND phone_no = '')
                    OR (method = 'EWALLET' AND phone_no <> '' AND account_no = '')
                )
            )$ddl$, new_s, v);

        EXECUTE format('CREATE INDEX IF NOT EXISTS idx_%1$s_lt_transaction ON %2$I.logs_transaction (transaction_id)', v, new_s);
        EXECUTE format('CREATE INDEX IF NOT EXISTS idx_%1$s_lt_order ON %2$I.logs_transaction (order_id)', v, new_s);
        EXECUTE format('CREATE INDEX IF NOT EXISTS idx_%1$s_lt_status_created ON %2$I.logs_transaction (status, created_at)', v, new_s);
        EXECUTE format('CREATE INDEX IF NOT EXISTS idx_%1$s_lc_vendor_ref ON %2$I.logs_callback (vendor_ref_id)', v, new_s);
        EXECUTE format('CREATE INDEX IF NOT EXISTS idx_%1$s_lc_created ON %2$I.logs_callback (created_at)', v, new_s);
    END LOOP;
END $$;
