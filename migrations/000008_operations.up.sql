CREATE TABLE reconciliation_runs (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 started_by UUID NOT NULL REFERENCES users(id),
 status TEXT NOT NULL CHECK (status IN ('completed','failed')),
 findings INTEGER NOT NULL DEFAULT 0 CHECK (findings >= 0),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE reconciliation_cases (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 run_id UUID NOT NULL REFERENCES reconciliation_runs(id),
 account_id UUID REFERENCES accounts(id),
 external_transaction_id UUID REFERENCES external_transactions(id),
 journal_transaction_id UUID REFERENCES journal_transactions(id),
 discrepancy_type TEXT NOT NULL CHECK (discrepancy_type IN ('missing_internal','missing_external','amount_mismatch','duplicate_external','status_mismatch')),
 status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','investigating','resolved')),
 summary TEXT NOT NULL,
 resolution_notes TEXT,
 resolved_by UUID REFERENCES users(id),
 resolved_at TIMESTAMPTZ,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_reconciliation_cases_status ON reconciliation_cases(status,created_at DESC);
CREATE TABLE audit_logs (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 actor_user_id UUID REFERENCES users(id),
 action TEXT NOT NULL,
 entity_type TEXT NOT NULL,
 entity_id TEXT,
 details JSONB NOT NULL DEFAULT '{}'::jsonb,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_audit_logs_created_at ON audit_logs(created_at DESC);
