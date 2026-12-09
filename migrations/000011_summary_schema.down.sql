-- Reverses 000011.

ALTER MATERIALIZED VIEW summary.mv_monthly_settlement SET SCHEMA public;

DROP TABLE IF EXISTS summary.balance_ledger;
DROP TABLE IF EXISTS summary.settle_histories;

DROP SCHEMA IF EXISTS summary;
