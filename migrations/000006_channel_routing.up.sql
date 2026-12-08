-- Channel routing layer. A payment channel (e.g. VA_BCA, QRIS) lists the
-- vendors that can serve it, each with a priority: the lowest number is tried
-- first, and the request switches to the next vendor when the current one is
-- unhealthy. A channel with no rows here keeps the legacy single-vendor routing.
CREATE TABLE IF NOT EXISTS channels (
    code        VARCHAR(32) PRIMARY KEY CHECK (code = UPPER(code)),
    name        VARCHAR(64) NOT NULL DEFAULT '',
    enabled     BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS channel_vendors (
    channel_code VARCHAR(32) NOT NULL REFERENCES channels (code) ON DELETE CASCADE,
    vendor_code  VARCHAR(16) NOT NULL REFERENCES vendors (code),
    priority     INTEGER NOT NULL CHECK (priority >= 1),
    enabled      BOOLEAN NOT NULL DEFAULT TRUE,
    PRIMARY KEY (channel_code, vendor_code),
    UNIQUE (channel_code, priority)
);
