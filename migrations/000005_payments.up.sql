CREATE TABLE payments (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 account_id UUID NOT NULL REFERENCES accounts(id),
 initiated_by UUID NOT NULL REFERENCES users(id),
 reference TEXT NOT NULL UNIQUE,
 provider_reference TEXT NOT NULL UNIQUE,
 recipient_name TEXT NOT NULL,
 recipient_account_mask TEXT NOT NULL,
 amount BIGINT NOT NULL CHECK (amount > 0),
 currency CHAR(3) NOT NULL DEFAULT 'USD' CHECK (currency = 'USD'),
 status TEXT NOT NULL CHECK (status IN ('pending','completed','returned')),
 journal_transaction_id UUID REFERENCES journal_transactions(id),
 return_journal_transaction_id UUID REFERENCES journal_transactions(id),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_payments_account_created ON payments(account_id,created_at DESC);

ALTER TABLE account_holds ALTER COLUMN card_transaction_id DROP NOT NULL;
ALTER TABLE account_holds ADD COLUMN payment_id UUID REFERENCES payments(id);
ALTER TABLE account_holds ADD CONSTRAINT account_holds_one_source CHECK (
 (card_transaction_id IS NOT NULL AND payment_id IS NULL) OR
 (card_transaction_id IS NULL AND payment_id IS NOT NULL)
);
CREATE UNIQUE INDEX idx_account_holds_payment_id ON account_holds(payment_id) WHERE payment_id IS NOT NULL;

ALTER TABLE idempotency_keys ADD COLUMN payment_id UUID REFERENCES payments(id);

CREATE TABLE payment_events (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 payment_id UUID NOT NULL REFERENCES payments(id),
 provider_event_id TEXT NOT NULL UNIQUE,
 event_type TEXT NOT NULL CHECK (event_type IN ('completed','returned')),
 request_hash TEXT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_payment_events_payment ON payment_events(payment_id,created_at);
