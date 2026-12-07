ALTER TABLE reconciliation_cases DROP CONSTRAINT reconciliation_cases_discrepancy_type_check;
ALTER TABLE reconciliation_cases ADD CONSTRAINT reconciliation_cases_discrepancy_type_check
  CHECK (discrepancy_type IN ('missing_internal','missing_external','amount_mismatch','duplicate_external','status_mismatch','date_mismatch','duplicate_internal'));
ALTER TABLE reconciliation_runs ADD COLUMN summary JSONB NOT NULL DEFAULT '{}'::jsonb;
