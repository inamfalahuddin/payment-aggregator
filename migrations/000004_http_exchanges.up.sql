-- Every inbound HTTP request and its response, stored raw so it can be replayed with curl.
-- Secret header values (API key, signatures, callback token) are redacted before insert.
CREATE TABLE IF NOT EXISTS http_exchanges (
    id                     BIGSERIAL PRIMARY KEY,
    request_id             TEXT        NOT NULL,
    correlation_id         TEXT        NOT NULL,
    merchant_id            TEXT        NOT NULL DEFAULT '',
    method                 TEXT        NOT NULL,
    path                   TEXT        NOT NULL,
    remote_ip              TEXT        NOT NULL DEFAULT '',
    request_headers        JSONB       NOT NULL DEFAULT '[]',
    request_body           BYTEA       NOT NULL DEFAULT ''::bytea,
    request_body_truncated BOOLEAN     NOT NULL DEFAULT FALSE,
    status_code            INTEGER     NOT NULL,
    response_headers       JSONB       NOT NULL DEFAULT '[]',
    response_body          BYTEA       NOT NULL DEFAULT ''::bytea,
    response_body_truncated BOOLEAN    NOT NULL DEFAULT FALSE,
    latency_ms             DOUBLE PRECISION NOT NULL,
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_http_exchanges_request_id ON http_exchanges (request_id);
CREATE INDEX IF NOT EXISTS idx_http_exchanges_correlation_id ON http_exchanges (correlation_id);
CREATE INDEX IF NOT EXISTS idx_http_exchanges_merchant_created ON http_exchanges (merchant_id, created_at DESC);
