CREATE TABLE journal_transactions (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 reference TEXT NOT NULL UNIQUE,
 transaction_type TEXT NOT NULL,
 description TEXT NOT NULL,
 status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','posted')),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 posted_at TIMESTAMPTZ
);
CREATE INDEX idx_journal_transactions_created_at ON journal_transactions(created_at DESC);
CREATE TABLE journal_entries (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 journal_transaction_id UUID NOT NULL REFERENCES journal_transactions(id),
 ledger_account_id UUID NOT NULL REFERENCES ledger_accounts(id),
 direction TEXT NOT NULL CHECK (direction IN ('debit','credit')),
 amount BIGINT NOT NULL CHECK (amount>0),
 currency CHAR(3) NOT NULL DEFAULT 'USD' CHECK (currency='USD'),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_journal_entries_ledger_account ON journal_entries(ledger_account_id);
CREATE INDEX idx_journal_entries_transaction ON journal_entries(journal_transaction_id);
CREATE TABLE idempotency_keys (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 scope TEXT NOT NULL,
 idempotency_key TEXT NOT NULL,
 request_hash TEXT NOT NULL,
 journal_transaction_id UUID REFERENCES journal_transactions(id),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 UNIQUE(scope,idempotency_key)
);
CREATE FUNCTION prevent_posted_journal_entry_mutation() RETURNS trigger AS $$
DECLARE parent_status TEXT; parent_id UUID;
BEGIN
 parent_id := CASE WHEN TG_OP='DELETE' THEN OLD.journal_transaction_id ELSE NEW.journal_transaction_id END;
 SELECT status INTO parent_status FROM journal_transactions WHERE id=parent_id;
 IF parent_status='posted' THEN RAISE EXCEPTION 'posted journal entries are immutable'; END IF;
 IF TG_OP='DELETE' THEN RETURN OLD; END IF;
 RETURN NEW;
END; $$ LANGUAGE plpgsql;
CREATE TRIGGER journal_entries_immutable BEFORE UPDATE OR DELETE ON journal_entries
FOR EACH ROW EXECUTE FUNCTION prevent_posted_journal_entry_mutation();
CREATE FUNCTION prevent_posted_journal_transaction_mutation() RETURNS trigger AS $$
BEGIN
 IF OLD.status='posted' THEN RAISE EXCEPTION 'posted journal transactions are immutable'; END IF;
 RETURN NEW;
END; $$ LANGUAGE plpgsql;
CREATE TRIGGER journal_transactions_immutable BEFORE UPDATE ON journal_transactions
FOR EACH ROW EXECUTE FUNCTION prevent_posted_journal_transaction_mutation();
CREATE FUNCTION validate_journal_transaction_posting() RETURNS trigger AS $$
DECLARE group_count INTEGER; bad_count INTEGER;
BEGIN
 IF NEW.status='posted' AND OLD.status<>'posted' THEN
  SELECT COUNT(*), COUNT(*) FILTER (WHERE debit_total<>credit_total OR debit_total=0)
  INTO group_count,bad_count
  FROM (
   SELECT currency,
    COALESCE(SUM(amount) FILTER (WHERE direction='debit'),0) debit_total,
    COALESCE(SUM(amount) FILTER (WHERE direction='credit'),0) credit_total
   FROM journal_entries WHERE journal_transaction_id=NEW.id GROUP BY currency
  ) balances;
  IF group_count=0 OR bad_count>0 THEN RAISE EXCEPTION 'journal transaction must contain balanced entries'; END IF;
  NEW.posted_at=NOW();
 END IF;
 RETURN NEW;
END; $$ LANGUAGE plpgsql;
CREATE TRIGGER journal_transaction_balance_check BEFORE UPDATE OF status ON journal_transactions
FOR EACH ROW EXECUTE FUNCTION validate_journal_transaction_posting();
