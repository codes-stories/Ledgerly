package operations

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/your-github-username/ledgerly/internal/middleware"
)

type Handler struct{ db *pgxpool.Pool }

func New(db *pgxpool.Pool) *Handler { return &Handler{db: db} }

func (h *Handler) Routes(r chi.Router) {
	r.Get("/overview", h.overview)
	r.Get("/businesses", h.businesses)
	r.Get("/accounts", h.accounts)
	r.Get("/transactions", h.transactions)
	r.Get("/cards", h.cards)
	r.Get("/payments", h.payments)
	r.Get("/webhooks", h.webhooks)
	r.Get("/external-transactions", h.externalTransactions)
	r.Post("/reconciliation/runs", h.runReconciliation)
	r.Get("/reconciliation/cases", h.cases)
	r.Post("/reconciliation/cases/{caseID}/resolve", h.resolveCase)
	r.Get("/audit", h.audit)
}

func (h *Handler) overview(w http.ResponseWriter, r *http.Request) {
	var businesses, accounts, openCases, webhookFailures int64
	err := h.db.QueryRow(r.Context(), `SELECT (SELECT COUNT(*) FROM businesses),(SELECT COUNT(*) FROM accounts),(SELECT COUNT(*) FROM reconciliation_cases WHERE status<>'resolved'),(SELECT COUNT(*) FROM webhook_events WHERE status='failed')`).Scan(&businesses, &accounts, &openCases, &webhookFailures)
	if err != nil {
		fail(w)
		return
	}
	write(w, 200, map[string]int64{"businesses": businesses, "accounts": accounts, "open_cases": openCases, "webhook_failures": webhookFailures})
}

func (h *Handler) businesses(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT b.id::text,b.display_name,b.legal_name,b.status,b.created_at,COUNT(DISTINCT a.id)::bigint FROM businesses b LEFT JOIN accounts a ON a.business_id=b.id GROUP BY b.id ORDER BY b.created_at DESC LIMIT 200`)
	if err != nil {
		fail(w)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, legal, status string
		var created any
		var count int64
		if err = rows.Scan(&id, &name, &legal, &status, &created, &count); err != nil {
			fail(w)
			return
		}
		out = append(out, map[string]any{"id": id, "display_name": name, "legal_name": legal, "status": status, "created_at": created, "accounts": count})
	}
	if rows.Err() != nil {
		fail(w)
		return
	}
	write(w, 200, map[string]any{"businesses": out})
}

func (h *Handler) accounts(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT a.id::text,b.id::text,b.display_name,a.account_number,a.currency,a.status,a.created_at,COALESCE(SUM(je.amount) FILTER(WHERE je.direction=la.normal_balance),0)::bigint-COALESCE(SUM(je.amount) FILTER(WHERE je.direction<>la.normal_balance),0)::bigint AS ledger,COALESCE((SELECT SUM(hold.amount) FROM account_holds hold WHERE hold.account_id=a.id AND hold.status='active'),0)::bigint AS holds FROM accounts a JOIN businesses b ON b.id=a.business_id JOIN ledger_accounts la ON la.account_id=a.id LEFT JOIN journal_entries je ON je.ledger_account_id=la.id AND EXISTS(SELECT 1 FROM journal_transactions jt WHERE jt.id=je.journal_transaction_id AND jt.status='posted') GROUP BY a.id,b.id ORDER BY a.created_at DESC LIMIT 500`)
	if err != nil {
		fail(w)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, bid, name, num, currency, status string
		var created any
		var ledger, holds int64
		if err = rows.Scan(&id, &bid, &name, &num, &currency, &status, &created, &ledger, &holds); err != nil {
			fail(w)
			return
		}
		out = append(out, map[string]any{"id": id, "business_id": bid, "business_name": name, "account_number": num, "currency": currency, "status": status, "created_at": created, "ledger_balance_cents": ledger, "active_holds_cents": holds, "available_balance_cents": ledger - holds})
	}
	if rows.Err() != nil {
		fail(w)
		return
	}
	write(w, 200, map[string]any{"accounts": out})
}

func (h *Handler) transactions(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT jt.id::text,jt.reference,jt.transaction_type,jt.description,jt.status,jt.created_at,COUNT(DISTINCT a.id)::bigint,COALESCE(SUM(je.amount) FILTER(WHERE je.direction='debit'),0)::bigint AS debit,COALESCE(SUM(je.amount) FILTER(WHERE je.direction='credit'),0)::bigint AS credit,MIN(je.currency) FROM journal_transactions jt LEFT JOIN journal_entries je ON je.journal_transaction_id=jt.id LEFT JOIN ledger_accounts la ON la.id=je.ledger_account_id LEFT JOIN accounts a ON a.id=la.account_id GROUP BY jt.id ORDER BY jt.created_at DESC LIMIT 500`)
	if err != nil {
		fail(w)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, ref, typ, desc, status, currency string
		var created any
		var n, debit, credit int64
		if err = rows.Scan(&id, &ref, &typ, &desc, &status, &created, &n, &debit, &credit, &currency); err != nil {
			fail(w)
			return
		}
		out = append(out, map[string]any{"id": id, "reference": ref, "transaction_type": typ, "description": desc, "status": status, "created_at": created, "account_count": n, "debit_cents": debit, "credit_cents": credit, "currency": currency})
	}
	if rows.Err() != nil {
		fail(w)
		return
	}
	write(w, 200, map[string]any{"transactions": out})
}

func (h *Handler) cards(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT ct.id::text,a.id::text,b.display_name,c.last4,ct.merchant,ct.authorized_amount,ct.settled_amount,ct.currency,ct.status,ct.created_at,ct.settlement_journal_transaction_id::text,ct.reversal_journal_transaction_id::text FROM card_transactions ct JOIN cards c ON c.id=ct.card_id JOIN accounts a ON a.id=ct.account_id JOIN businesses b ON b.id=a.business_id ORDER BY ct.created_at DESC LIMIT 500`)
	if err != nil {
		fail(w)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, aid, biz, last4, merchant, currency, status string
		var authorized, settled int64
		var created any
		var settle, reverse *string
		if err = rows.Scan(&id, &aid, &biz, &last4, &merchant, &authorized, &settled, &currency, &status, &created, &settle, &reverse); err != nil {
			fail(w)
			return
		}
		out = append(out, map[string]any{"id": id, "account_id": aid, "business_name": biz, "card_last4": last4, "merchant": merchant, "authorized_amount_cents": authorized, "settled_amount_cents": settled, "currency": currency, "status": status, "created_at": created, "settlement_journal_transaction_id": settle, "reversal_journal_transaction_id": reverse})
	}
	if rows.Err() != nil {
		fail(w)
		return
	}
	write(w, 200, map[string]any{"card_transactions": out})
}

func (h *Handler) payments(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT p.id::text,a.id::text,b.display_name,p.reference,p.provider_reference,p.recipient_name,p.recipient_account_mask,p.amount,p.currency,p.status,p.created_at,p.journal_transaction_id::text,p.return_journal_transaction_id::text FROM payments p JOIN accounts a ON a.id=p.account_id JOIN businesses b ON b.id=a.business_id ORDER BY p.created_at DESC LIMIT 500`)
	if err != nil {
		fail(w)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, aid, biz, ref, pref, name, mask, currency, status string
		var amount int64
		var created any
		var journal, ret *string
		if err = rows.Scan(&id, &aid, &biz, &ref, &pref, &name, &mask, &amount, &currency, &status, &created, &journal, &ret); err != nil {
			fail(w)
			return
		}
		out = append(out, map[string]any{"id": id, "account_id": aid, "business_name": biz, "reference": ref, "provider_reference": pref, "recipient_name": name, "recipient_account_mask": mask, "amount_cents": amount, "currency": currency, "status": status, "created_at": created, "journal_transaction_id": journal, "return_journal_transaction_id": ret})
	}
	if rows.Err() != nil {
		fail(w)
		return
	}
	write(w, 200, map[string]any{"payments": out})
}

func (h *Handler) webhooks(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT id::text,provider,provider_event_id,event_type,status,failure_reason,received_at,processed_at,payload FROM webhook_events ORDER BY received_at DESC LIMIT 500`)
	if err != nil {
		fail(w)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, provider, event, typ, status string
		var reason *string
		var received any
		var processed any
		var payload []byte
		if err = rows.Scan(&id, &provider, &event, &typ, &status, &reason, &received, &processed, &payload); err != nil {
			fail(w)
			return
		}
		var data any
		_ = json.Unmarshal(payload, &data)
		out = append(out, map[string]any{"id": id, "provider": provider, "provider_event_id": event, "event_type": typ, "status": status, "failure_reason": reason, "received_at": received, "processed_at": processed, "payload": data})
	}
	if rows.Err() != nil {
		fail(w)
		return
	}
	write(w, 200, map[string]any{"webhook_events": out})
}

func (h *Handler) externalTransactions(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT et.id::text,a.id::text,b.display_name,eba.name,eba.mask,et.provider_transaction_id,et.amount,et.currency,et.name,et.merchant_name,et.transaction_date,et.is_pending,et.status,et.updated_at FROM external_transactions et JOIN external_bank_accounts eba ON eba.id=et.external_bank_account_id JOIN plaid_items pi ON pi.id=eba.plaid_item_id JOIN accounts a ON a.id=pi.account_id JOIN businesses b ON b.id=a.business_id WHERE et.status<>'removed' ORDER BY et.transaction_date DESC LIMIT 500`)
	if err != nil {
		fail(w)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, aid, biz, bank, mask, provider, currency, name, status string
		var amount int64
		var merchant *string
		var date any
		var pending bool
		var updated any
		if err = rows.Scan(&id, &aid, &biz, &bank, &mask, &provider, &amount, &currency, &name, &merchant, &date, &pending, &status, &updated); err != nil {
			fail(w)
			return
		}
		out = append(out, map[string]any{"id": id, "account_id": aid, "business_name": biz, "bank_account": bank, "account_mask": mask, "provider_transaction_id": provider, "amount_cents": amount, "currency": currency, "name": name, "merchant_name": merchant, "transaction_date": date, "is_pending": pending, "status": status, "updated_at": updated})
	}
	if rows.Err() != nil {
		fail(w)
		return
	}
	write(w, 200, map[string]any{"external_transactions": out})
}

func (h *Handler) runReconciliation(w http.ResponseWriter, r *http.Request) {
	uid, _ := middleware.UserID(r.Context())
	tx, err := h.db.Begin(r.Context())
	if err != nil {
		fail(w)
		return
	}
	defer tx.Rollback(r.Context())
	var runID string
	if err = tx.QueryRow(r.Context(), `INSERT INTO reconciliation_runs(started_by,status) VALUES($1::uuid,'completed') RETURNING id::text`, uid).Scan(&runID); err != nil {
		fail(w)
		return
	}
	// Match imported expenses to customer ledger debits using exact cents, currency, and calendar date.
	_, err = tx.Exec(r.Context(), `INSERT INTO reconciliation_cases(run_id,account_id,external_transaction_id,journal_transaction_id,discrepancy_type,summary)
SELECT $1::uuid,pi.account_id,et.id,COALESCE(exact.journal_id,near.journal_id),
CASE WHEN et.status='pending' AND exact.journal_id IS NOT NULL THEN 'status_mismatch' WHEN dup.n>1 THEN 'duplicate_external' WHEN exact.journal_id IS NOT NULL THEN 'duplicate_external' WHEN near.journal_id IS NOT NULL THEN 'amount_mismatch' ELSE 'missing_internal' END,
CASE WHEN et.status='pending' AND exact.journal_id IS NOT NULL THEN 'External transaction is pending while a matching internal journal is posted.' WHEN dup.n>1 OR exact.journal_id IS NOT NULL THEN 'Multiple imported external records match this posted internal ledger transaction.' WHEN near.journal_id IS NOT NULL THEN 'A posted internal transaction exists on this date, but its amount differs from the external record.' ELSE 'No posted internal transaction matches the external amount, currency, and date.' END
FROM external_transactions et JOIN external_bank_accounts eba ON eba.id=et.external_bank_account_id JOIN plaid_items pi ON pi.id=eba.plaid_item_id
LEFT JOIN LATERAL (SELECT jt.id journal_id FROM journal_transactions jt JOIN journal_entries je ON je.journal_transaction_id=jt.id JOIN ledger_accounts la ON la.id=je.ledger_account_id WHERE jt.status='posted' AND la.account_id=pi.account_id AND je.currency=et.currency AND je.amount=abs(et.amount) AND jt.created_at::date=et.transaction_date AND la.normal_balance<>je.direction ORDER BY jt.created_at LIMIT 1) exact ON TRUE
LEFT JOIN LATERAL (SELECT jt.id journal_id FROM journal_transactions jt JOIN journal_entries je ON je.journal_transaction_id=jt.id JOIN ledger_accounts la ON la.id=je.ledger_account_id WHERE jt.status='posted' AND la.account_id=pi.account_id AND je.currency=et.currency AND je.amount<>abs(et.amount) AND jt.created_at::date=et.transaction_date AND la.normal_balance<>je.direction ORDER BY jt.created_at LIMIT 1) near ON TRUE
LEFT JOIN LATERAL (SELECT COUNT(*)::bigint n FROM external_transactions dupe JOIN external_bank_accounts dba ON dba.id=dupe.external_bank_account_id WHERE dba.plaid_item_id=pi.id AND dupe.status='posted' AND dupe.currency=et.currency AND dupe.amount=et.amount AND dupe.transaction_date=et.transaction_date) dup ON TRUE
WHERE et.status IN ('posted','pending') AND (exact.journal_id IS NULL OR dup.n>1 OR (et.status='pending' AND exact.journal_id IS NOT NULL)) AND NOT EXISTS(SELECT 1 FROM reconciliation_cases rc WHERE rc.external_transaction_id=et.id AND rc.status<>'resolved')`, runID)
	if err != nil {
		fail(w)
		return
	}
	_, err = tx.Exec(r.Context(), `INSERT INTO reconciliation_cases(run_id,account_id,journal_transaction_id,discrepancy_type,summary)
SELECT $1::uuid,la.account_id,jt.id,'missing_external','No imported external transaction matches this posted card settlement or outbound payment.'
FROM journal_transactions jt JOIN journal_entries je ON je.journal_transaction_id=jt.id JOIN ledger_accounts la ON la.id=je.ledger_account_id
WHERE jt.status='posted' AND jt.transaction_type IN ('card_settlement','outbound_payment') AND la.account_id IS NOT NULL AND je.direction<>la.normal_balance
AND EXISTS(SELECT 1 FROM plaid_items pi WHERE pi.account_id=la.account_id AND pi.status='active')
AND NOT EXISTS(SELECT 1 FROM external_transactions et JOIN external_bank_accounts eba ON eba.id=et.external_bank_account_id JOIN plaid_items pi ON pi.id=eba.plaid_item_id WHERE pi.account_id=la.account_id AND et.status='posted' AND et.currency=je.currency AND abs(et.amount)=je.amount AND et.transaction_date=jt.created_at::date)
AND NOT EXISTS(SELECT 1 FROM reconciliation_cases rc WHERE rc.journal_transaction_id=jt.id AND rc.status<>'resolved')`, runID)
	if err != nil {
		fail(w)
		return
	}
	var findings int64
	if err = tx.QueryRow(r.Context(), `SELECT COUNT(*) FROM reconciliation_cases WHERE run_id=$1::uuid`, runID).Scan(&findings); err != nil {
		fail(w)
		return
	}
	if _, err = tx.Exec(r.Context(), `UPDATE reconciliation_runs SET findings=$2 WHERE id=$1::uuid`, runID, findings); err != nil {
		fail(w)
		return
	}
	if err = audit(r, tx, uid, "reconciliation.run", "reconciliation_run", runID, map[string]int64{"findings": findings}); err != nil {
		fail(w)
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		fail(w)
		return
	}
	write(w, 201, map[string]any{"run_id": runID, "findings": findings, "status": "completed"})
}

func (h *Handler) cases(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT rc.id::text,rc.run_id::text,rc.account_id::text,rc.external_transaction_id::text,rc.journal_transaction_id::text,rc.discrepancy_type,rc.status,rc.summary,rc.resolution_notes,rc.created_at,rc.updated_at,b.display_name,et.amount,et.currency,et.name,et.transaction_date,jt.reference FROM reconciliation_cases rc LEFT JOIN accounts a ON a.id=rc.account_id LEFT JOIN businesses b ON b.id=a.business_id LEFT JOIN external_transactions et ON et.id=rc.external_transaction_id LEFT JOIN journal_transactions jt ON jt.id=rc.journal_transaction_id ORDER BY rc.created_at DESC LIMIT 500`)
	if err != nil {
		fail(w)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, run, typ, status, summary string
		var account, external, journal, notes, biz, ref *string
		var created, updated any
		var amount *int64
		var currency, name *string
		var date any
		if err = rows.Scan(&id, &run, &account, &external, &journal, &typ, &status, &summary, &notes, &created, &updated, &biz, &amount, &currency, &name, &date, &ref); err != nil {
			fail(w)
			return
		}
		out = append(out, map[string]any{"id": id, "run_id": run, "account_id": account, "external_transaction_id": external, "journal_transaction_id": journal, "discrepancy_type": typ, "status": status, "summary": summary, "resolution_notes": notes, "created_at": created, "updated_at": updated, "business_name": biz, "external_amount_cents": amount, "currency": currency, "external_name": name, "transaction_date": date, "journal_reference": ref})
	}
	if rows.Err() != nil {
		fail(w)
		return
	}
	write(w, 200, map[string]any{"cases": out})
}

func (h *Handler) resolveCase(w http.ResponseWriter, r *http.Request) {
	uid, _ := middleware.UserID(r.Context())
	var in struct {
		Notes string `json:"notes"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil || len(in.Notes) < 3 || len(in.Notes) > 2000 {
		write(w, 400, map[string]string{"error": "notes must contain 3-2000 characters"})
		return
	}
	tx, err := h.db.Begin(r.Context())
	if err != nil {
		fail(w)
		return
	}
	defer tx.Rollback(r.Context())
	id := chi.URLParam(r, "caseID")
	var oldStatus string
	err = tx.QueryRow(r.Context(), `UPDATE reconciliation_cases SET status='resolved',resolution_notes=$2,resolved_by=$3::uuid,resolved_at=now(),updated_at=now() WHERE id=$1::uuid AND status<>'resolved' RETURNING status`, id, in.Notes, uid).Scan(&oldStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		write(w, 404, map[string]string{"error": "open case not found"})
		return
	}
	if err != nil {
		fail(w)
		return
	}
	if err = audit(r, tx, uid, "reconciliation_case.resolve", "reconciliation_case", id, map[string]string{"notes": in.Notes}); err != nil {
		fail(w)
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		fail(w)
		return
	}
	write(w, 200, map[string]string{"id": id, "status": "resolved"})
}

func (h *Handler) audit(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT al.id::text,al.actor_user_id::text,u.email,al.action,al.entity_type,al.entity_id,al.details,al.created_at FROM audit_logs al LEFT JOIN users u ON u.id=al.actor_user_id ORDER BY al.created_at DESC LIMIT 500`)
	if err != nil {
		fail(w)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, action, entity string
		var actor, email, entityID *string
		var details []byte
		var created any
		if err = rows.Scan(&id, &actor, &email, &action, &entity, &entityID, &details, &created); err != nil {
			fail(w)
			return
		}
		var d any
		_ = json.Unmarshal(details, &d)
		out = append(out, map[string]any{"id": id, "actor_user_id": actor, "actor_email": email, "action": action, "entity_type": entity, "entity_id": entityID, "details": d, "created_at": created})
	}
	if rows.Err() != nil {
		fail(w)
		return
	}
	write(w, 200, map[string]any{"audit_logs": out})
}

func audit(r *http.Request, tx pgx.Tx, uid, action, entity, id string, details any) error {
	raw, e := json.Marshal(details)
	if e != nil {
		return e
	}
	_, e = tx.Exec(r.Context(), `INSERT INTO audit_logs(actor_user_id,action,entity_type,entity_id,details) VALUES($1::uuid,$2,$3,$4,$5::jsonb)`, uid, action, entity, id, string(raw))
	return e
}
func fail(w http.ResponseWriter) {
	write(w, 500, map[string]string{"error": "operations request failed"})
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
