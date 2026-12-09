-- Reverses 000010: merchants.accounts goes back to public.merchants.

DROP TABLE IF EXISTS merchants.payment_networks;
DROP TABLE IF EXISTS merchants.balances;

ALTER TABLE merchants.accounts RENAME TO merchants;
ALTER TABLE merchants.merchants SET SCHEMA public;

DROP SCHEMA IF EXISTS merchants;
