-- Reference table for payment vendors. transactions.vendor_code must name a row
-- here, so a typo or an unregistered vendor cannot be stored. The API syncs the
-- enabled vendors from the registry at startup, so adding a vendor module needs
-- no schema change.
CREATE TABLE IF NOT EXISTS vendors (
    code        VARCHAR(16) PRIMARY KEY CHECK (code = UPPER(code)),
    enabled     BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO vendors (code) VALUES ('XENDIT'), ('DOKU'), ('MIDTRANS'), ('MANJO')
ON CONFLICT (code) DO NOTHING;

-- Vendors that already have transactions are kept, even if no longer configured,
-- so the foreign key below can be added without failing on history.
INSERT INTO vendors (code, enabled)
SELECT DISTINCT vendor_code, FALSE FROM transactions
ON CONFLICT (code) DO NOTHING;

ALTER TABLE transactions
    ADD CONSTRAINT fk_transactions_vendor
    FOREIGN KEY (vendor_code) REFERENCES vendors (code);
