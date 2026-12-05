CREATE TABLE plaid_items (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 account_id UUID NOT NULL REFERENCES accounts(id),
 provider_item_id TEXT NOT NULL UNIQUE,
 encrypted_access_token BYTEA NOT NULL,
 token_nonce BYTEA NOT NULL,
 transactions_cursor TEXT NOT NULL DEFAULT '',
 status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','error','disconnected')),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_plaid_items_account ON plaid_items(account_id);

CREATE TABLE external_bank_accounts (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 plaid_item_id UUID NOT NULL REFERENCES plaid_items(id),
 provider_account_id TEXT NOT NULL,
 name TEXT NOT NULL,
 official_name TEXT,
 mask TEXT,
 account_type TEXT NOT NULL,
 account_subtype TEXT,
 currency CHAR(3) NOT NULL DEFAULT 'USD',
 status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','closed')),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 UNIQUE(plaid_item_id,provider_account_id)
);
CREATE INDEX idx_external_bank_accounts_item ON external_bank_accounts(plaid_item_id);

CREATE TABLE external_transactions (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 external_bank_account_id UUID NOT NULL REFERENCES external_bank_accounts(id),
 provider_transaction_id TEXT NOT NULL,
 amount BIGINT NOT NULL,
 currency CHAR(3) NOT NULL,
 name TEXT NOT NULL,
 merchant_name TEXT,
 transaction_date DATE NOT NULL,
 is_pending BOOLEAN NOT NULL DEFAULT FALSE,
 status TEXT NOT NULL CHECK (status IN ('pending','posted','removed')),
 provider_updated_at TIMESTAMPTZ,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 UNIQUE(external_bank_account_id,provider_transaction_id)
);
CREATE INDEX idx_external_transactions_account_date ON external_transactions(external_bank_account_id,transaction_date DESC);
