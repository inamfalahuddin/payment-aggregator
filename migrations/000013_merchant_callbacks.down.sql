-- Reverts 000013_merchant_callbacks.up.sql. Application code that reads callback_url
-- must be rolled back before this runs.

DROP TRIGGER IF EXISTS trg_outbound_enqueue_callback ON transaction.outbound;
DROP TRIGGER IF EXISTS trg_inbound_enqueue_callback ON transaction.inbound;
DROP TRIGGER IF EXISTS trg_outbound_fill_callback_url ON transaction.outbound;
DROP TRIGGER IF EXISTS trg_inbound_fill_callback_url ON transaction.inbound;

DROP FUNCTION IF EXISTS transaction.enqueue_outbound_callback();
DROP FUNCTION IF EXISTS transaction.enqueue_inbound_callback();
DROP FUNCTION IF EXISTS transaction.fill_callback_url();

DROP TABLE IF EXISTS transaction.merchant_callback_attempts;
DROP TABLE IF EXISTS transaction.merchant_callbacks;

ALTER TABLE transaction.outbound DROP COLUMN IF EXISTS callback_url;
ALTER TABLE transaction.inbound DROP COLUMN IF EXISTS callback_url;
