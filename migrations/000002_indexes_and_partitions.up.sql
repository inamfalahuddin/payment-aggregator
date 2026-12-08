CREATE INDEX IF NOT EXISTS idx_tx_merchant_status_covering
ON transactions (merchant_id, status, created_at DESC)
INCLUDE (order_id, vendor_code, payment_channel, amount, fee_amount, currency);

CREATE INDEX IF NOT EXISTS idx_tx_merchant_created_id
ON transactions (merchant_id, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_tx_pending_reconcile
ON transactions (vendor_code, created_at)
WHERE status IN ('PENDING', 'PENDING_AMBIGUOUS');

CREATE INDEX IF NOT EXISTS idx_tx_vendor_ref
ON transactions (vendor_code, vendor_ref_id)
WHERE vendor_ref_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_outbox_pending
ON outbox_events (next_retry_at, created_at)
WHERE status = 'PENDING';
