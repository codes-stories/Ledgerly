package operations

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Tolerance configures how far a near match may deviate before it is surfaced
// for reviewer attention. Matched (auto) pairs are always exact cents and the
// exact calendar day; tolerance only ever creates review cases, never silent matches.
type Tolerance struct {
	Cents int64
	Days  int64
}

// DefaultTolerance is one cent and one calendar day.
var DefaultTolerance = Tolerance{Cents: 1, Days: 1}

// RunReconciliation executes the matching engine inside one transaction and
// persists a run, classified findings and a per-type summary (including the
// matched count). It is used by the HTTP handler and by API startup so that
// operators can inspect results without any mutation endpoint.
func RunReconciliation(ctx context.Context, db *pgxpool.Pool, startedBy string, tol Tolerance) (string, int64, map[string]any, error) {
	if tol.Cents < 0 || tol.Cents > 100 || tol.Days < 0 || tol.Days > 30 {
		return "", 0, nil, fmt.Errorf("reconciliation tolerance out of range: cents=%d days=%d", tol.Cents, tol.Days)
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return "", 0, nil, err
	}
	defer tx.Rollback(ctx)

	var runID string
	if err := tx.QueryRow(ctx, `INSERT INTO reconciliation_runs(started_by,status) VALUES($1::uuid,'completed') RETURNING id::text`, startedBy).Scan(&runID); err != nil {
		return "", 0, nil, err
	}

	// External-driven findings: status, duplicate, date/amount near matches and
	// unmatched external records. Exact cents plus the exact calendar day with
	// a single external record is the only automatic "matched" classification.
	_, err = tx.Exec(ctx, `INSERT INTO reconciliation_cases(run_id,account_id,external_transaction_id,journal_transaction_id,discrepancy_type,summary)
SELECT $1::uuid,pi.account_id,et.id,COALESCE(exact.journal_id,near.journal_id),
CASE
	WHEN et.status IN ('pending','removed') AND exact.journal_id IS NOT NULL THEN 'status_mismatch'
	WHEN dup.n>1 THEN 'duplicate_external'
	WHEN near.journal_id IS NOT NULL AND near.amount_equal THEN 'date_mismatch'
	WHEN near.journal_id IS NOT NULL THEN 'amount_mismatch'
	ELSE 'missing_internal'
END,
CASE
	WHEN et.status IN ('pending','removed') AND exact.journal_id IS NOT NULL THEN
		'Status discrepancy: external transaction is '||et.status||' while a matching internal journal is posted.'
	WHEN dup.n>1 THEN
		'Duplicate external transactions: '||dup.n::text||' imported records share amount '||abs(et.amount)::text||' cents on '||et.transaction_date::text||'.'
	WHEN near.journal_id IS NOT NULL AND near.amount_equal THEN
		'Date discrepancy: external '||abs(et.amount)::text||' cents on '||et.transaction_date::text||'; internal '||near.amount::text||' cents posted on '||near.posted_on::text||'. Amounts match exactly; dates differ by at most '||$3::text||' day(s).'
	WHEN near.journal_id IS NOT NULL THEN
		'Amount discrepancy: external '||abs(et.amount)::text||' cents on '||et.transaction_date::text||'; internal '||near.amount::text||' cents posted on '||near.posted_on::text||'. Amounts differ by at most '||$2::text||' cent(s) and dates by at most '||$3::text||' day(s).'
	ELSE
		'Unmatched external transaction: no posted internal transaction matches '||abs(et.amount)::text||' cents ('||et.name||') on '||et.transaction_date::text||'.'
END
FROM external_transactions et
JOIN external_bank_accounts eba ON eba.id=et.external_bank_account_id
JOIN plaid_items pi ON pi.id=eba.plaid_item_id
LEFT JOIN LATERAL (SELECT jt.id journal_id FROM journal_transactions jt JOIN journal_entries je ON je.journal_transaction_id=jt.id JOIN ledger_accounts la ON la.id=je.ledger_account_id WHERE jt.status='posted' AND la.account_id=pi.account_id AND je.currency=et.currency AND je.amount=abs(et.amount) AND jt.created_at::date=et.transaction_date AND la.normal_balance<>je.direction ORDER BY jt.created_at LIMIT 1) exact ON TRUE
LEFT JOIN LATERAL (SELECT jt.id journal_id,je.amount,jt.created_at::date posted_on,(je.amount=abs(et.amount)) amount_equal FROM journal_transactions jt JOIN journal_entries je ON je.journal_transaction_id=jt.id JOIN ledger_accounts la ON la.id=je.ledger_account_id WHERE jt.status='posted' AND la.account_id=pi.account_id AND je.currency=et.currency AND abs(je.amount-abs(et.amount))<=$2 AND jt.created_at::date BETWEEN et.transaction_date-$3::int AND et.transaction_date+$3::int AND NOT (je.amount=abs(et.amount) AND jt.created_at::date=et.transaction_date) AND la.normal_balance<>je.direction ORDER BY abs(je.amount-abs(et.amount)),abs(jt.created_at::date-et.transaction_date),jt.created_at LIMIT 1) near ON TRUE
LEFT JOIN LATERAL (SELECT COUNT(*)::bigint n FROM external_transactions dupe JOIN external_bank_accounts dba ON dba.id=dupe.external_bank_account_id WHERE dba.plaid_item_id=pi.id AND dupe.status='posted' AND dupe.currency=et.currency AND dupe.amount=et.amount AND dupe.transaction_date=et.transaction_date) dup ON TRUE
WHERE et.status IN ('posted','pending','removed')
AND (et.status<>'removed' OR exact.journal_id IS NOT NULL)
AND (exact.journal_id IS NULL OR dup.n>1 OR et.status IN ('pending','removed'))
AND NOT EXISTS(SELECT 1 FROM reconciliation_cases rc WHERE rc.external_transaction_id=et.id AND rc.status<>'resolved')`,
		runID, tol.Cents, tol.Days)
	if err != nil {
		return "", 0, nil, err
	}

	// Duplicate internal postings: two or more posted journals of the same
	// account, amount, currency, direction, type and day are flagged for review.
	_, err = tx.Exec(ctx, `INSERT INTO reconciliation_cases(run_id,account_id,journal_transaction_id,discrepancy_type,summary)
SELECT $1::uuid,la.account_id,jt.id,'duplicate_internal',
	'Duplicate internal postings: '||grp.n::text||' posted '||jt.transaction_type||' transactions of '||je.amount::text||' cents on '||jt.created_at::date::text||' share this account, currency, and direction.'
FROM journal_transactions jt
JOIN journal_entries je ON je.journal_transaction_id=jt.id
JOIN ledger_accounts la ON la.id=je.ledger_account_id
CROSS JOIN LATERAL (SELECT COUNT(DISTINCT jt2.id)::bigint n FROM journal_transactions jt2 JOIN journal_entries je2 ON je2.journal_transaction_id=jt2.id JOIN ledger_accounts la2 ON la2.id=je2.ledger_account_id WHERE jt2.status='posted' AND jt2.transaction_type IN ('card_settlement','outbound_payment','payment_return') AND la2.account_id=la.account_id AND je2.amount=je.amount AND je2.currency=je.currency AND je2.direction=je.direction AND jt2.created_at::date=jt.created_at::date) grp
WHERE jt.status='posted' AND jt.transaction_type IN ('card_settlement','outbound_payment','payment_return')
AND la.account_id IS NOT NULL AND grp.n>1
AND NOT EXISTS(SELECT 1 FROM reconciliation_cases rc WHERE rc.journal_transaction_id=jt.id AND rc.status<>'resolved')`,
		runID)
	if err != nil {
		return "", 0, nil, err
	}

	// Unmatched internal postings: money-out journals with no external record
	// within tolerance, for accounts that actually import bank activity.
	_, err = tx.Exec(ctx, `INSERT INTO reconciliation_cases(run_id,account_id,journal_transaction_id,discrepancy_type,summary)
SELECT $1::uuid,la.account_id,jt.id,'missing_external',
	'Unmatched internal transaction: no imported external transaction matches '||je.amount::text||' cents ('||jt.transaction_type||') posted on '||jt.created_at::date::text||'.'
FROM journal_transactions jt
JOIN journal_entries je ON je.journal_transaction_id=jt.id
JOIN ledger_accounts la ON la.id=je.ledger_account_id
WHERE jt.status='posted' AND jt.transaction_type IN ('card_settlement','outbound_payment')
AND la.account_id IS NOT NULL AND je.direction<>la.normal_balance
AND EXISTS(SELECT 1 FROM plaid_items pi WHERE pi.account_id=la.account_id AND pi.status='active')
AND NOT EXISTS(SELECT 1 FROM external_transactions et JOIN external_bank_accounts eba ON eba.id=et.external_bank_account_id JOIN plaid_items pi ON pi.id=eba.plaid_item_id WHERE pi.account_id=la.account_id AND et.status='posted' AND et.currency=je.currency AND abs(abs(et.amount)-je.amount)<=$2 AND et.transaction_date BETWEEN jt.created_at::date-$3::int AND jt.created_at::date+$3::int)
AND NOT EXISTS(SELECT 1 FROM reconciliation_cases rc WHERE rc.journal_transaction_id=jt.id AND rc.status<>'resolved')`,
		runID, tol.Cents, tol.Days)
	if err != nil {
		return "", 0, nil, err
	}

	var findings int64
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM reconciliation_cases WHERE run_id=$1::uuid`, runID).Scan(&findings); err != nil {
		return "", 0, nil, err
	}

	var matched int64
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM external_transactions et
JOIN external_bank_accounts eba ON eba.id=et.external_bank_account_id
JOIN plaid_items pi ON pi.id=eba.plaid_item_id
LEFT JOIN LATERAL (SELECT jt.id journal_id FROM journal_transactions jt JOIN journal_entries je ON je.journal_transaction_id=jt.id JOIN ledger_accounts la ON la.id=je.ledger_account_id WHERE jt.status='posted' AND la.account_id=pi.account_id AND je.currency=et.currency AND je.amount=abs(et.amount) AND jt.created_at::date=et.transaction_date AND la.normal_balance<>je.direction ORDER BY jt.created_at LIMIT 1) exact ON TRUE
LEFT JOIN LATERAL (SELECT COUNT(*)::bigint n FROM external_transactions dupe JOIN external_bank_accounts dba ON dba.id=dupe.external_bank_account_id WHERE dba.plaid_item_id=pi.id AND dupe.status='posted' AND dupe.currency=et.currency AND dupe.amount=et.amount AND dupe.transaction_date=et.transaction_date) dup ON TRUE
WHERE et.status='posted' AND exact.journal_id IS NOT NULL AND dup.n=1`).Scan(&matched); err != nil {
		return "", 0, nil, err
	}

	summary := map[string]any{}
	var rawCounts []byte
	if err := tx.QueryRow(ctx, `SELECT COALESCE(jsonb_object_agg(discrepancy_type,cnt),'{}'::jsonb) FROM (SELECT discrepancy_type,COUNT(*)::bigint cnt FROM reconciliation_cases WHERE run_id=$1::uuid GROUP BY discrepancy_type) counts`, runID).Scan(&rawCounts); err != nil {
		return "", 0, nil, err
	}
	var byType map[string]int64
	if err := json.Unmarshal(rawCounts, &byType); err != nil {
		return "", 0, nil, err
	}
	for k, v := range byType {
		summary[k] = v
	}
	summary["matched"] = matched

	raw, err := json.Marshal(summary)
	if err != nil {
		return "", 0, nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE reconciliation_runs SET findings=$2,summary=$3::jsonb WHERE id=$1::uuid`, runID, findings, string(raw)); err != nil {
		return "", 0, nil, err
	}
	if err := audit(ctx, tx, startedBy, "reconciliation.run", "reconciliation_run", runID, map[string]any{"findings": findings, "summary": summary}); err != nil {
		return "", 0, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", 0, nil, err
	}
	return runID, findings, summary, nil
}
