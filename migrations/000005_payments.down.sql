DROP TABLE IF EXISTS payment_events;
DROP INDEX IF EXISTS idx_account_holds_payment_id;
ALTER TABLE account_holds DROP CONSTRAINT IF EXISTS account_holds_one_source;
ALTER TABLE account_holds DROP COLUMN IF EXISTS payment_id;
ALTER TABLE account_holds ALTER COLUMN card_transaction_id SET NOT NULL;
ALTER TABLE idempotency_keys DROP COLUMN IF EXISTS payment_id;
DROP TABLE IF EXISTS payments;
