DELETE FROM reconciliation_cases WHERE discrepancy_type IN ('date_mismatch','duplicate_internal');
ALTER TABLE reconciliation_cases DROP CONSTRAINT reconciliation_cases_discrepancy_type_check;
ALTER TABLE reconciliation_cases ADD CONSTRAINT reconciliation_cases_discrepancy_type_check
  CHECK (discrepancy_type IN ('missing_internal','missing_external','amount_mismatch','duplicate_external','status_mismatch'));
ALTER TABLE reconciliation_runs DROP COLUMN summary;
