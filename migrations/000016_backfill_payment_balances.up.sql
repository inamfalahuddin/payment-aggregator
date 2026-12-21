-- Credit the active balance for payments that succeeded before balances were posted
-- on success. The amount credited is the net the merchant keeps: amount - fee - refunded,
-- the same figure transaction.inbound_entity uses. A payment is credited only when it
-- has no TRANSACTION row in summary.balance_ledger yet, so re-running this is safe.

INSERT INTO merchants.balances (merchant_id)
SELECT id FROM merchants.accounts
ON CONFLICT (merchant_id) DO NOTHING;

WITH eligible AS (
    SELECT i.id, i.merchant_id, i.created_at,
           i.amount - i.fee_amount - i.refunded_amount AS net
    FROM transaction.inbound i
    WHERE i.status IN ('SUCCESS', 'PARTIALLY_REFUNDED', 'REFUNDED')
      AND i.amount - i.fee_amount - i.refunded_amount > 0
      AND NOT EXISTS (
          SELECT 1 FROM summary.balance_ledger l
          WHERE l.reference_type = 'TRANSACTION' AND l.reference_id = i.id::text
      )
),
ledger AS (
    INSERT INTO summary.balance_ledger (
        merchant_id, direction, bucket, amount, balance_after, reference_type, reference_id, description, created_at
    )
    SELECT e.merchant_id, 'CREDIT', 'ACTIVE', e.net,
           b.active_balance + SUM(e.net) OVER (PARTITION BY e.merchant_id ORDER BY e.created_at, e.id),
           'TRANSACTION', e.id::text, 'Backfill saldo pembayaran sukses', e.created_at
    FROM eligible e
    JOIN merchants.balances b ON b.merchant_id = e.merchant_id
    RETURNING merchant_id, amount
)
UPDATE merchants.balances b
SET active_balance = b.active_balance + s.total, updated_at = NOW()
FROM (SELECT merchant_id, SUM(amount) AS total FROM ledger GROUP BY merchant_id) s
WHERE b.merchant_id = s.merchant_id;
