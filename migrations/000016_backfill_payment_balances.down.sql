-- Reverse the backfill: take back the credits it posted and remove its ledger rows.
-- Credits posted by the application on success (description 'Pembayaran sukses') are kept.
UPDATE merchants.balances b
SET active_balance = b.active_balance - s.total, updated_at = NOW()
FROM (
    SELECT merchant_id, SUM(amount) AS total
    FROM summary.balance_ledger
    WHERE reference_type = 'TRANSACTION' AND description = 'Backfill saldo pembayaran sukses'
    GROUP BY merchant_id
) s
WHERE b.merchant_id = s.merchant_id;

DELETE FROM summary.balance_ledger
WHERE reference_type = 'TRANSACTION' AND description = 'Backfill saldo pembayaran sukses';
