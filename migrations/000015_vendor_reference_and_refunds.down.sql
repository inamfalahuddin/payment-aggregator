DROP TABLE IF EXISTS transaction.refunds;
ALTER TABLE transaction.inbound DROP COLUMN IF EXISTS vendor_reference_no;
