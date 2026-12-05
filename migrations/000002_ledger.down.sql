DROP TRIGGER IF EXISTS journal_transaction_balance_check ON journal_transactions;
DROP FUNCTION IF EXISTS validate_journal_transaction_posting();
DROP TRIGGER IF EXISTS journal_transactions_immutable ON journal_transactions;
DROP FUNCTION IF EXISTS prevent_posted_journal_transaction_mutation();
DROP TRIGGER IF EXISTS journal_entries_immutable ON journal_entries;
DROP FUNCTION IF EXISTS prevent_posted_journal_entry_mutation();
DROP TABLE IF EXISTS idempotency_keys;
DROP TABLE IF EXISTS journal_entries;
DROP TABLE IF EXISTS journal_transactions;
