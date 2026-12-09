-- Reverses 000012: checkout links go back into payment_code, then the new columns are dropped.
UPDATE transaction.inbound
SET payment_code = payment_url
WHERE payment_code IS NULL AND payment_url IS NOT NULL;

ALTER TABLE transaction.inbound
    DROP COLUMN IF EXISTS payment_method,
    DROP COLUMN IF EXISTS payment_url;
