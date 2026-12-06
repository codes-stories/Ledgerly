CREATE TABLE beneficiaries (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 payer_account_id UUID NOT NULL REFERENCES accounts(id),
 ledgerly_user_id UUID REFERENCES users(id),
 beneficiary_type TEXT NOT NULL CHECK (beneficiary_type IN ('ledgerly','external')),
 display_name TEXT NOT NULL,
 email TEXT,
 mobile TEXT,
 destination_fingerprint TEXT NOT NULL,
 destination_mask TEXT NOT NULL,
 bank_name TEXT,
 routing_mask TEXT,
 verification_status TEXT NOT NULL CHECK (verification_status IN ('ledgerly_account_verified','external_unverified','customer_attested','rejected')),
 verified_at TIMESTAMPTZ,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 UNIQUE(payer_account_id,destination_fingerprint)
);
CREATE INDEX idx_beneficiaries_payer_created ON beneficiaries(payer_account_id,created_at DESC);

CREATE TABLE beneficiary_verifications (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 beneficiary_id UUID NOT NULL REFERENCES beneficiaries(id),
 initiated_by UUID NOT NULL REFERENCES users(id),
 status TEXT NOT NULL CHECK (status IN ('matched_internal_account','customer_attested','rejected')),
 method TEXT NOT NULL,
 evidence_reference TEXT,
 details JSONB NOT NULL DEFAULT '{}'::jsonb,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_beneficiary_verifications_beneficiary ON beneficiary_verifications(beneficiary_id,created_at DESC);

CREATE TABLE payment_confirmations (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 account_id UUID NOT NULL REFERENCES accounts(id),
 initiated_by UUID NOT NULL REFERENCES users(id),
 beneficiary_id UUID NOT NULL REFERENCES beneficiaries(id),
 request_hash TEXT NOT NULL,
 amount BIGINT NOT NULL CHECK (amount > 0),
 currency CHAR(3) NOT NULL DEFAULT 'USD' CHECK(currency='USD'),
 purpose TEXT NOT NULL,
 invoice_reference TEXT,
 fee_amount BIGINT NOT NULL DEFAULT 0 CHECK(fee_amount >= 0),
 total_debit BIGINT NOT NULL CHECK(total_debit >= amount),
 status TEXT NOT NULL DEFAULT 'awaiting_confirmation' CHECK(status IN ('awaiting_confirmation','confirmed','cancelled','expired')),
 expires_at TIMESTAMPTZ NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 confirmed_at TIMESTAMPTZ
);
CREATE INDEX idx_payment_confirmations_owner ON payment_confirmations(account_id,initiated_by,status,expires_at);

ALTER TABLE payments ADD COLUMN beneficiary_id UUID REFERENCES beneficiaries(id);
ALTER TABLE payments ADD COLUMN payment_confirmation_id UUID UNIQUE REFERENCES payment_confirmations(id);
ALTER TABLE payments ADD COLUMN purpose TEXT NOT NULL DEFAULT 'Business payment';
ALTER TABLE payments ADD COLUMN invoice_reference TEXT;
ALTER TABLE payments ADD COLUMN failure_reason TEXT;
ALTER TABLE payments ADD COLUMN completed_at TIMESTAMPTZ;
ALTER TABLE payments ADD COLUMN fee_amount BIGINT NOT NULL DEFAULT 0 CHECK(fee_amount >= 0);
ALTER TABLE payments DROP CONSTRAINT payments_status_check;
ALTER TABLE payments ADD CONSTRAINT payments_status_check CHECK(status IN ('pending','processing','completed','failed','returned','cancelled'));
ALTER TABLE payment_events DROP CONSTRAINT payment_events_event_type_check;
ALTER TABLE payment_events ADD CONSTRAINT payment_events_event_type_check CHECK(event_type IN ('processing','completed','failed','returned','cancelled'));

CREATE TABLE settlement_records (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 payment_id UUID NOT NULL UNIQUE REFERENCES payments(id),
 status TEXT NOT NULL DEFAULT 'pending_review' CHECK(status IN ('pending_review','on_hold','information_requested','approved','rejected','simulated_settled')),
 settlement_amount BIGINT NOT NULL CHECK(settlement_amount >= 0),
 fee_amount BIGINT NOT NULL DEFAULT 0 CHECK(fee_amount >= 0),
 tax_amount BIGINT NOT NULL DEFAULT 0 CHECK(tax_amount >= 0),
 tax_snapshot JSONB NOT NULL DEFAULT '[]'::jsonb,
 settlement_reference TEXT NOT NULL UNIQUE,
 provider_reference TEXT,
 supporting_invoice TEXT,
 evidence_reference TEXT,
 action_reason TEXT,
 reviewed_by UUID REFERENCES users(id),
 reviewed_at TIMESTAMPTZ,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_settlement_records_status ON settlement_records(status,created_at DESC);

CREATE TABLE tax_jurisdictions (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 code TEXT NOT NULL UNIQUE,
 display_name TEXT NOT NULL,
 currency CHAR(3) NOT NULL,
 enabled BOOLEAN NOT NULL DEFAULT FALSE,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE tax_rules (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 jurisdiction_id UUID NOT NULL REFERENCES tax_jurisdictions(id),
 rule_key TEXT NOT NULL,
 transaction_type TEXT NOT NULL,
 tax_basis TEXT NOT NULL CHECK(tax_basis IN ('service_fee','underlying_service','none')),
 valid_from DATE NOT NULL,
 valid_to DATE,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 UNIQUE(jurisdiction_id,rule_key)
);
CREATE TABLE tax_rule_versions (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 tax_rule_id UUID NOT NULL REFERENCES tax_rules(id),
 version INTEGER NOT NULL CHECK(version > 0),
 rate_basis_points INTEGER NOT NULL CHECK(rate_basis_points >= 0 AND rate_basis_points <= 100000),
 components JSONB NOT NULL DEFAULT '[]'::jsonb,
 rounding_mode TEXT NOT NULL CHECK(rounding_mode IN ('half_up','half_even','down')),
 active BOOLEAN NOT NULL DEFAULT FALSE,
 created_by UUID REFERENCES users(id),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 UNIQUE(tax_rule_id,version)
);
CREATE INDEX idx_tax_rule_versions_active ON tax_rule_versions(tax_rule_id,active);
CREATE UNIQUE INDEX idx_tax_rule_one_active_version ON tax_rule_versions(tax_rule_id) WHERE active;
CREATE FUNCTION protect_used_tax_rule_version() RETURNS trigger AS $$
BEGIN
 IF TG_OP='DELETE' THEN
  IF EXISTS(SELECT 1 FROM tax_calculations WHERE tax_rule_version_id=OLD.id) OR EXISTS(SELECT 1 FROM invoices WHERE tax_rule_version_id=OLD.id) THEN
   RAISE EXCEPTION 'tax rule version is referenced by an issued financial record';
  END IF;
  RETURN OLD;
 END IF;
 IF EXISTS(SELECT 1 FROM tax_calculations WHERE tax_rule_version_id=OLD.id) OR EXISTS(SELECT 1 FROM invoices WHERE tax_rule_version_id=OLD.id) THEN
  IF NEW.tax_rule_id<>OLD.tax_rule_id OR NEW.version<>OLD.version OR NEW.rate_basis_points<>OLD.rate_basis_points OR NEW.components<>OLD.components OR NEW.rounding_mode<>OLD.rounding_mode THEN
   RAISE EXCEPTION 'tax rule version used by a financial record is immutable';
  END IF;
 END IF;
 RETURN NEW;
END; $$ LANGUAGE plpgsql;
CREATE TRIGGER tax_rule_version_immutable BEFORE UPDATE OR DELETE ON tax_rule_versions FOR EACH ROW EXECUTE FUNCTION protect_used_tax_rule_version();
CREATE TABLE tax_calculations (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 payment_id UUID REFERENCES payments(id),
 tax_rule_version_id UUID REFERENCES tax_rule_versions(id),
 transaction_type TEXT NOT NULL,
 tax_basis TEXT NOT NULL,
 taxable_amount BIGINT NOT NULL CHECK(taxable_amount >= 0),
 tax_amount BIGINT NOT NULL CHECK(tax_amount >= 0),
 currency CHAR(3) NOT NULL,
 component_snapshot JSONB NOT NULL DEFAULT '[]'::jsonb,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE invoices (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 account_id UUID NOT NULL REFERENCES accounts(id),
 payment_id UUID REFERENCES payments(id),
 issuer_user_id UUID NOT NULL REFERENCES users(id),
 recipient_user_id UUID REFERENCES users(id),
 invoice_number TEXT NOT NULL UNIQUE,
 jurisdiction_code TEXT NOT NULL,
 currency CHAR(3) NOT NULL,
 issue_date DATE NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('issued','paid','void')),
 supplier_snapshot JSONB NOT NULL,
 recipient_snapshot JSONB NOT NULL,
 subtotal BIGINT NOT NULL CHECK(subtotal >= 0),
 fee_amount BIGINT NOT NULL CHECK(fee_amount >= 0),
 tax_amount BIGINT NOT NULL CHECK(tax_amount >= 0),
 total_amount BIGINT NOT NULL CHECK(total_amount >= 0),
 paid_amount BIGINT NOT NULL DEFAULT 0 CHECK(paid_amount >= 0),
 tax_rule_version_id UUID REFERENCES tax_rule_versions(id),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_invoices_issuer_date ON invoices(issuer_user_id,issue_date DESC);
CREATE TABLE invoice_items (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 invoice_id UUID NOT NULL REFERENCES invoices(id),
 description TEXT NOT NULL,
 quantity BIGINT NOT NULL CHECK(quantity > 0),
 unit_amount BIGINT NOT NULL CHECK(unit_amount >= 0),
 hsn_sac TEXT,
 taxable BOOLEAN NOT NULL DEFAULT FALSE,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE invoice_tax_components (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 invoice_id UUID NOT NULL REFERENCES invoices(id),
 component_code TEXT NOT NULL,
 label TEXT NOT NULL,
 rate_basis_points INTEGER NOT NULL CHECK(rate_basis_points >= 0),
 amount BIGINT NOT NULL CHECK(amount >= 0)
);
CREATE TABLE invoice_documents (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 invoice_id UUID NOT NULL REFERENCES invoices(id),
 content_type TEXT NOT NULL DEFAULT 'application/pdf',
 document_bytes BYTEA NOT NULL,
 sha256 TEXT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 UNIQUE(invoice_id,sha256)
);
CREATE FUNCTION prevent_issued_invoice_mutation() RETURNS trigger AS $$
BEGIN RAISE EXCEPTION 'issued invoices are immutable; issue an adjustment document'; END; $$ LANGUAGE plpgsql;
CREATE TRIGGER invoices_immutable BEFORE UPDATE OR DELETE ON invoices FOR EACH ROW EXECUTE FUNCTION prevent_issued_invoice_mutation();
CREATE TRIGGER invoice_items_immutable BEFORE UPDATE OR DELETE ON invoice_items FOR EACH ROW EXECUTE FUNCTION prevent_issued_invoice_mutation();
CREATE TRIGGER invoice_tax_components_immutable BEFORE UPDATE OR DELETE ON invoice_tax_components FOR EACH ROW EXECUTE FUNCTION prevent_issued_invoice_mutation();
CREATE TRIGGER invoice_documents_immutable BEFORE UPDATE OR DELETE ON invoice_documents FOR EACH ROW EXECUTE FUNCTION prevent_issued_invoice_mutation();

CREATE TABLE invoice_adjustments (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 invoice_id UUID NOT NULL REFERENCES invoices(id),
 adjustment_type TEXT NOT NULL CHECK(adjustment_type IN ('credit_note','debit_note')),
 document_number TEXT NOT NULL UNIQUE,
 amount BIGINT NOT NULL CHECK(amount > 0),
 reason TEXT NOT NULL,
 issued_by UUID NOT NULL REFERENCES users(id),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
