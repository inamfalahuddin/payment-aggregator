-- Reverses 000008. The vendor schemas themselves are left in place (dropping one
-- would delete its logs); only the objects this migration introduced are removed.
-- logs_transaction goes back to transaction_logs, and the schemas go back to the
-- names used before this migration (xendit, doku, midtrans, manjo).

DO $$
DECLARE
    v      TEXT;
    new_s  TEXT;
BEGIN
    FOREACH v IN ARRAY ARRAY['xendit', 'doku', 'midtrans', 'manjo'] LOOP
        new_s := 'vendor_' || v;

        EXECUTE format('DROP TABLE IF EXISTS %I.logs_callback', new_s);
        EXECUTE format('DROP TABLE IF EXISTS %I.logs_beneficiary', new_s);

        IF to_regclass(format('%I.logs_transaction', new_s)) IS NOT NULL THEN
            EXECUTE format('ALTER TABLE %I.logs_transaction RENAME TO transaction_logs', new_s);
            EXECUTE format('ALTER INDEX IF EXISTS %I.idx_%s_lt_transaction RENAME TO idx_%s_tl_transaction', new_s, v, v);
            EXECUTE format('ALTER INDEX IF EXISTS %I.idx_%s_lt_order RENAME TO idx_%s_tl_order', new_s, v, v);
            EXECUTE format('ALTER INDEX IF EXISTS %I.idx_%s_lt_status_created RENAME TO idx_%s_tl_status_created', new_s, v, v);
        END IF;

        IF EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = new_s)
           AND NOT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = v) THEN
            EXECUTE format('ALTER SCHEMA %I RENAME TO %I', new_s, v);
        END IF;
    END LOOP;
END $$;
