CREATE TABLE funding_intents (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 account_id UUID NOT NULL REFERENCES accounts(id),
 initiated_by UUID NOT NULL REFERENCES users(id),
 provider TEXT NOT NULL CHECK (provider='stripe'),
 provider_payment_intent_id TEXT UNIQUE,
 amount BIGINT NOT NULL CHECK (amount > 0),
 currency CHAR(3) NOT NULL DEFAULT 'USD' CHECK (currency='USD'),
 status TEXT NOT NULL CHECK (status IN ('pending','succeeded','failed')),
 journal_transaction_id UUID REFERENCES journal_transactions(id),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_funding_intents_account_created ON funding_intents(account_id,created_at DESC);
ALTER TABLE idempotency_keys ADD COLUMN funding_intent_id UUID REFERENCES funding_intents(id);

CREATE TABLE webhook_events (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 provider TEXT NOT NULL,
 provider_event_id TEXT NOT NULL,
 event_type TEXT NOT NULL,
 payload JSONB NOT NULL,
 status TEXT NOT NULL DEFAULT 'received' CHECK (status IN ('received','processed','ignored','failed')),
 failure_reason TEXT,
 received_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 processed_at TIMESTAMPTZ,
 UNIQUE(provider,provider_event_id)
);
CREATE INDEX idx_webhook_events_received ON webhook_events(received_at DESC);
