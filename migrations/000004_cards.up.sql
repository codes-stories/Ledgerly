CREATE TABLE cards (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 account_id UUID NOT NULL REFERENCES accounts(id),
 last4 CHAR(4) NOT NULL,
 status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','frozen','closed')),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_cards_account_id ON cards(account_id);

CREATE TABLE card_transactions (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 card_id UUID NOT NULL REFERENCES cards(id),
 account_id UUID NOT NULL REFERENCES accounts(id),
 merchant TEXT NOT NULL,
 authorized_amount BIGINT NOT NULL CHECK (authorized_amount > 0),
 settled_amount BIGINT NOT NULL DEFAULT 0 CHECK (settled_amount >= 0),
 settlement_journal_transaction_id UUID REFERENCES journal_transactions(id),
 reversal_journal_transaction_id UUID REFERENCES journal_transactions(id),
 currency CHAR(3) NOT NULL DEFAULT 'USD' CHECK (currency = 'USD'),
 status TEXT NOT NULL CHECK (status IN ('authorized','settled','reversed','declined')),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_card_transactions_account_created ON card_transactions(account_id,created_at DESC);

CREATE TABLE account_holds (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 account_id UUID NOT NULL REFERENCES accounts(id),
 card_transaction_id UUID NOT NULL UNIQUE REFERENCES card_transactions(id),
 amount BIGINT NOT NULL CHECK (amount > 0),
 currency CHAR(3) NOT NULL DEFAULT 'USD' CHECK (currency = 'USD'),
 status TEXT NOT NULL CHECK (status IN ('active','released')),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 released_at TIMESTAMPTZ
);
CREATE INDEX idx_account_holds_active ON account_holds(account_id) WHERE status='active';

CREATE TABLE card_events (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 card_transaction_id UUID NOT NULL REFERENCES card_transactions(id),
 provider_event_id TEXT NOT NULL UNIQUE,
 event_type TEXT NOT NULL CHECK (event_type IN ('authorization','settlement','reversal')),
 request_hash TEXT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_card_events_transaction ON card_events(card_transaction_id,created_at);
