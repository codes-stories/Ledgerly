DROP TRIGGER IF EXISTS payment_returns_immutable ON payment_returns;
DROP TRIGGER IF EXISTS settlements_immutable ON settlements;
DROP FUNCTION IF EXISTS prevent_settlement_history_mutation();

DROP TABLE IF EXISTS transaction_fee_components;
DROP TABLE IF EXISTS transaction_tax_components;
DROP TABLE IF EXISTS transaction_relationships;
DROP TABLE IF EXISTS payment_returns;
DROP TABLE IF EXISTS settlements;

DROP INDEX IF EXISTS idx_payments_receiver_user;
DROP INDEX IF EXISTS idx_payments_receiver_account;
ALTER TABLE payments DROP CONSTRAINT IF EXISTS payments_settlement_totals_within_amount;
ALTER TABLE payments DROP COLUMN IF EXISTS settlement_status;
ALTER TABLE payments DROP COLUMN IF EXISTS returned_amount;
ALTER TABLE payments DROP COLUMN IF EXISTS settled_amount;
ALTER TABLE payments DROP COLUMN IF EXISTS receiver_user_id;
ALTER TABLE payments DROP COLUMN IF EXISTS receiver_account_id;
