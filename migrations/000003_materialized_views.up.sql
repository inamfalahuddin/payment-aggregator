CREATE MATERIALIZED VIEW IF NOT EXISTS mv_monthly_settlement AS
SELECT
    merchant_id,
    vendor_code,
    DATE_TRUNC('month', created_at AT TIME ZONE 'Asia/Jakarta')::DATE AS periode_bulan,
    COUNT(*) AS total_transaksi,
    COUNT(*) FILTER (WHERE status = 'SUCCESS') AS transaksi_sukses,
    COALESCE(SUM(amount) FILTER (WHERE status = 'SUCCESS'), 0) AS total_gmv_sukses,
    COALESCE(SUM(fee_amount) FILTER (WHERE status = 'SUCCESS'), 0) AS total_pendapatan_fee,
    ROUND(
        100.0 * COUNT(*) FILTER (WHERE status = 'SUCCESS') / NULLIF(COUNT(*), 0),
        2
    ) AS success_rate_persen
FROM transactions
GROUP BY merchant_id, vendor_code, DATE_TRUNC('month', created_at AT TIME ZONE 'Asia/Jakarta');

CREATE UNIQUE INDEX IF NOT EXISTS idx_mv_monthly_settlement_pk
ON mv_monthly_settlement (merchant_id, vendor_code, periode_bulan);
