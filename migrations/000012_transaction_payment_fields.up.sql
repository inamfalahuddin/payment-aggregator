-- Raw payment data and checkout links are stored apart.
--   payment_code    raw instrument the customer pays with: QR string (QRIS) or virtual account number
--   payment_method  which instrument it is, e.g. QRIS, VIRTUAL_ACCOUNT_BNI, CHECKOUT_LINK
--   payment_url     hosted checkout page, only when the vendor returned one
ALTER TABLE transaction.inbound
    ADD COLUMN IF NOT EXISTS payment_method VARCHAR(32),
    ADD COLUMN IF NOT EXISTS payment_url    TEXT;

-- Rows written before this migration may hold a checkout link in payment_code. Move it out.
UPDATE transaction.inbound
SET payment_url = payment_code,
    payment_code = NULL,
    payment_method = 'CHECKOUT_LINK'
WHERE payment_code LIKE 'http%';
