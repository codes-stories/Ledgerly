-- Receiver-controlled settlement model.
-- The original payment is never modified or deleted; settlement allocations and
-- compensating returns are recorded as separate, linked financial records.

ALTER TABLE payments
  ADD COLUMN receiver_account_id UUID REFERENCES accounts(id),
  ADD COLUMN receiver_user_id UUID REFERENCES users(id),
  ADD COLUMN settled_amount BIGINT NOT NULL DEFAULT 0 CHECK (settled_amount >= 0),
  ADD COLUMN returned_amount BIGINT NOT NULL DEFAULT 0 CHECK (returned_amount >= 0),
  ADD COLUMN settlement_status TEXT NOT NULL DEFAULT 'unsettled'
    CHECK (settlement_status IN ('unsettled', 'partially_settled', 'fully_settled'));

ALTER TABLE payments ADD CONSTRAINT payments_settlement_totals_within_amount
  CHECK (settled_amount + returned_amount <= amount);

CREATE INDEX idx_payments_receiver_account ON payments(receiver_account_id, created_at DESC) WHERE receiver_account_id IS NOT NULL;
CREATE INDEX idx_payments_receiver_user ON payments(receiver_user_id, created_at DESC) WHERE receiver_user_id IS NOT NULL;

-- One row per receiver settlement operation. settlement_amount is a retained
-- allocation of funds the receiver already holds; it is not debited again.
CREATE TABLE settlements (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  payment_id UUID NOT NULL REFERENCES payments(id),
  receiver_account_id UUID NOT NULL REFERENCES accounts(id),
  receiver_user_id UUID NOT NULL REFERENCES users(id),
  settlement_amount BIGINT NOT NULL CHECK (settlement_amount > 0),
  returned_amount BIGINT NOT NULL DEFAULT 0 CHECK (returned_amount >= 0),
  fee_amount BIGINT NOT NULL DEFAULT 0 CHECK (fee_amount >= 0),
  tax_amount BIGINT NOT NULL DEFAULT 0 CHECK (tax_amount >= 0),
  currency CHAR(3) NOT NULL DEFAULT 'USD' CHECK (currency = 'USD'),
  settlement_reference TEXT NOT NULL UNIQUE,
  idempotency_key TEXT NOT NULL,
  request_hash TEXT NOT NULL,
  return_journal_transaction_id UUID REFERENCES journal_transactions(id),
  status TEXT NOT NULL DEFAULT 'completed' CHECK (status IN ('completed', 'failed')),
  created_by UUID NOT NULL REFERENCES users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (payment_id, idempotency_key)
);
CREATE INDEX idx_settlements_receiver ON settlements(receiver_account_id, created_at DESC);
CREATE INDEX idx_settlements_payment ON settlements(payment_id, created_at);

-- Compensating return of the unsettled remainder to the original sender.
CREATE TABLE payment_returns (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  payment_id UUID NOT NULL REFERENCES payments(id),
  settlement_id UUID REFERENCES settlements(id),
  sender_account_id UUID NOT NULL REFERENCES accounts(id),
  returning_account_id UUID NOT NULL REFERENCES accounts(id),
  amount BIGINT NOT NULL CHECK (amount > 0),
  currency CHAR(3) NOT NULL DEFAULT 'USD' CHECK (currency = 'USD'),
  reference TEXT NOT NULL UNIQUE,
  journal_transaction_id UUID NOT NULL REFERENCES journal_transactions(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_payment_returns_payment ON payment_returns(payment_id, created_at);
CREATE INDEX idx_payment_returns_sender ON payment_returns(sender_account_id, created_at DESC);

-- Parent/child links between payments, settlements, returns and journals so
-- every visualization node is traceable to persisted records.
CREATE TABLE transaction_relationships (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  source_type TEXT NOT NULL CHECK (source_type IN ('payment', 'settlement', 'payment_return', 'journal_transaction', 'card_transaction')),
  source_id UUID NOT NULL,
  target_type TEXT NOT NULL CHECK (target_type IN ('payment', 'settlement', 'payment_return', 'journal_transaction', 'card_transaction')),
  target_id UUID NOT NULL,
  relationship TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (source_type, source_id, target_type, target_id, relationship)
);
CREATE INDEX idx_transaction_relationships_source ON transaction_relationships(source_type, source_id);
CREATE INDEX idx_transaction_relationships_target ON transaction_relationships(target_type, target_id);

-- Per-record tax and fee breakdowns. Rows are written only when a configured
-- rule or fee applies; absence of rows means "not applicable".
CREATE TABLE transaction_tax_components (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  payment_id UUID REFERENCES payments(id),
  settlement_id UUID REFERENCES settlements(id),
  component_code TEXT NOT NULL,
  label TEXT NOT NULL,
  rate_basis_points BIGINT NOT NULL DEFAULT 0 CHECK (rate_basis_points >= 0),
  amount BIGINT NOT NULL DEFAULT 0 CHECK (amount >= 0),
  currency CHAR(3) NOT NULL DEFAULT 'USD',
  tax_basis TEXT NOT NULL DEFAULT 'none' CHECK (tax_basis IN ('service_fee', 'underlying_service', 'none')),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CHECK (payment_id IS NOT NULL OR settlement_id IS NOT NULL)
);
CREATE INDEX idx_transaction_tax_components_settlement ON transaction_tax_components(settlement_id);
CREATE INDEX idx_transaction_tax_components_payment ON transaction_tax_components(payment_id);

CREATE TABLE transaction_fee_components (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  payment_id UUID REFERENCES payments(id),
  settlement_id UUID REFERENCES settlements(id),
  component_code TEXT NOT NULL,
  label TEXT NOT NULL,
  fee_kind TEXT NOT NULL DEFAULT 'platform_fee' CHECK (fee_kind IN ('platform_fee', 'payment_processing_fee')),
  amount BIGINT NOT NULL DEFAULT 0 CHECK (amount >= 0),
  currency CHAR(3) NOT NULL DEFAULT 'USD',
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CHECK (payment_id IS NOT NULL OR settlement_id IS NOT NULL)
);
CREATE INDEX idx_transaction_fee_components_settlement ON transaction_fee_components(settlement_id);
CREATE INDEX idx_transaction_fee_components_payment ON transaction_fee_components(payment_id);

-- Settlement and return records are immutable financial history.
CREATE FUNCTION prevent_settlement_history_mutation() RETURNS trigger AS $$
BEGIN
  RAISE EXCEPTION 'settlement history is immutable; record a compensating adjustment instead';
END; $$ LANGUAGE plpgsql;
CREATE TRIGGER settlements_immutable BEFORE UPDATE OR DELETE ON settlements FOR EACH ROW EXECUTE FUNCTION prevent_settlement_history_mutation();
CREATE TRIGGER payment_returns_immutable BEFORE UPDATE OR DELETE ON payment_returns FOR EACH ROW EXECUTE FUNCTION prevent_settlement_history_mutation();
