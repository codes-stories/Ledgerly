package operations

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/your-github-username/ledgerly/internal/middleware"
	taxpkg "github.com/your-github-username/ledgerly/internal/tax"
)

type Handler struct{ db *pgxpool.Pool }

func New(db *pgxpool.Pool) *Handler { return &Handler{db: db} }

func (h *Handler) Routes(r chi.Router) {
	r.Get("/overview", h.overview)
	r.Get("/businesses", h.businesses)
	r.Get("/accounts", h.accounts)
	r.Get("/transactions", h.transactions)
	r.Get("/transactions/{transactionID}", h.transactionDetail)
	r.Get("/cards", h.cards)
	r.Get("/payments", h.payments)
	r.Get("/payments/{paymentID}", h.opsPaymentDetail)
	r.Get("/settlements", h.settlements)
	r.Get("/users", h.users)
	r.Get("/users/{userID}", h.userDetail)
	r.Get("/users/{userID}/accounts", h.userAccounts)
	r.Get("/users/{userID}/transactions", h.userTransactions)
	r.Post("/settlements/{settlementID}/action", h.settlementAction)
	r.Get("/tax-rules", h.taxRules)
	r.Post("/tax-rules", h.configureTaxRule)
	r.Get("/webhooks", h.webhooks)
	r.Get("/external-transactions", h.externalTransactions)
	r.Post("/reconciliation/runs", h.runReconciliation)
	r.Get("/reconciliation/cases", h.cases)
	r.Post("/reconciliation/cases/{caseID}/resolve", h.resolveCase)
	r.Get("/audit", h.audit)
}

// opsPaymentDetail returns a single payment with its settlements, returns and
// relationship records for operator review.
func (h *Handler) opsPaymentDetail(w http.ResponseWriter, r *http.Request) {
	detail, err := h.paymentDetail(r.Context(), chi.URLParam(r, "paymentID"))
	if errors.Is(err, ErrNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "payment not found"})
		return
	}
	if err != nil {
		fail(w)
		return
	}
	write(w, http.StatusOK, detail)
}

func (h *Handler) settlements(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT sr.id::text,sr.payment_id::text,p.reference,p.status,p.amount,p.currency,p.purpose,p.recipient_name,p.recipient_account_mask,p.provider_reference,
		sr.settlement_amount,sr.fee_amount,sr.tax_amount,sr.tax_snapshot,sr.settlement_reference,sr.provider_reference,sr.supporting_invoice,sr.evidence_reference,sr.status,sr.action_reason,sr.reviewed_by::text,sr.reviewed_at,sr.created_at,a.account_number,b.display_name
		FROM settlement_records sr JOIN payments p ON p.id=sr.payment_id JOIN accounts a ON a.id=p.account_id JOIN businesses b ON b.id=a.business_id
		ORDER BY sr.created_at DESC LIMIT 500`)
	if err != nil {
		fail(w)
		return
	}
	defer rows.Close()
	result := []map[string]any{}
	for rows.Next() {
		var id, paymentID, paymentRef, paymentStatus, currency, purpose, recipient, recipientMask, providerRef, settlementRef, settlementProvider, status, account, business string
		var amount, settlementAmount, fee, tax int64
		var taxRaw []byte
		var supportingInvoice, evidence, reason, reviewedBy *string
		var reviewedAt, createdAt any
		if err := rows.Scan(&id, &paymentID, &paymentRef, &paymentStatus, &amount, &currency, &purpose, &recipient, &recipientMask, &providerRef, &settlementAmount, &fee, &tax, &taxRaw, &settlementRef, &settlementProvider, &supportingInvoice, &evidence, &status, &reason, &reviewedBy, &reviewedAt, &createdAt, &account, &business); err != nil {
			fail(w)
			return
		}
		var components any
		_ = json.Unmarshal(taxRaw, &components)
		result = append(result, map[string]any{"id": id, "payment_id": paymentID, "payment_reference": paymentRef, "payment_status": paymentStatus, "amount_cents": amount, "currency": currency, "purpose": purpose, "recipient_name": recipient, "recipient_account_mask": recipientMask, "provider_reference": providerRef, "settlement_amount_cents": settlementAmount, "fee_cents": fee, "tax_cents": tax, "tax_components": components, "settlement_reference": settlementRef, "settlement_provider_reference": settlementProvider, "supporting_invoice": supportingInvoice, "evidence_reference": evidence, "status": status, "action_reason": reason, "reviewed_by": reviewedBy, "reviewed_at": reviewedAt, "created_at": createdAt, "account_number": account, "business_name": business, "settlement_type": "simulated; provider evidence not connected"})
	}
	if rows.Err() != nil {
		fail(w)
		return
	}
	// Receiver settlements: allocations made directly by the receiver against
	// received payments (distinct from the legacy settlement_records queue).
	receiverRows, err := h.db.Query(r.Context(), `SELECT s.id::text,p.id::text,p.reference,p.recipient_name,p.amount,p.currency,s.settlement_amount,s.returned_amount,s.tax_amount,s.fee_amount,s.status,s.settlement_reference,s.created_at,a.account_number
		FROM settlements s JOIN payments p ON p.id=s.payment_id JOIN accounts a ON a.id=s.receiver_account_id
		ORDER BY s.created_at DESC LIMIT 500`)
	if err != nil {
		fail(w)
		return
	}
	defer receiverRows.Close()
	receiverSettlements := []map[string]any{}
	for receiverRows.Next() {
		var id, paymentID, paymentRef, recipient, currency, status, settlementRef, account string
		var paymentAmount, amount, returned, tax, fee int64
		var created any
		if err := receiverRows.Scan(&id, &paymentID, &paymentRef, &recipient, &paymentAmount, &currency, &amount, &returned, &tax, &fee, &status, &settlementRef, &created, &account); err != nil {
			fail(w)
			return
		}
		receiverSettlements = append(receiverSettlements, map[string]any{"id": id, "payment_id": paymentID, "payment_reference": paymentRef,
			"recipient_name": recipient, "payment_amount_cents": paymentAmount, "currency": currency,
			"settlement_amount_cents": amount, "returned_amount_cents": returned, "tax_cents": tax, "fee_cents": fee,
			"status": status, "settlement_reference": settlementRef, "created_at": created, "account_number": maskAccountNumber(account),
			"settlement_model": "retained_allocation"})
	}
	if receiverRows.Err() != nil {
		fail(w)
		return
	}
	write(w, http.StatusOK, map[string]any{"settlements": result, "receiver_settlements": receiverSettlements})
}

func (h *Handler) settlementAction(w http.ResponseWriter, r *http.Request) {
	uid, _ := middleware.UserID(r.Context())
	var in struct {
		Action            string `json:"action"`
		Reason            string `json:"reason"`
		EvidenceReference string `json:"evidence_reference"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in) != nil || len(in.Reason) < 3 || len(in.Reason) > 2000 {
		write(w, 400, map[string]string{"error": "action and a 3-2000 character reason are required"})
		return
	}
	statusByAction := map[string]string{"approve": "approved", "reject": "rejected", "hold": "on_hold", "request_information": "information_requested"}
	status, ok := statusByAction[in.Action]
	if !ok {
		write(w, 400, map[string]string{"error": "unsupported settlement action"})
		return
	}
	if in.Action == "approve" && len(in.EvidenceReference) < 3 {
		write(w, 422, map[string]string{"error": "supporting evidence is required before settlement approval"})
		return
	}
	tx, err := h.db.Begin(r.Context())
	if err != nil {
		fail(w)
		return
	}
	defer tx.Rollback(r.Context())
	id := chi.URLParam(r, "settlementID")
	var paymentID, previousStatus string
	err = tx.QueryRow(r.Context(), `UPDATE settlement_records sr SET status=$2,action_reason=$3,evidence_reference=NULLIF($4,''),reviewed_by=$5::uuid,reviewed_at=NOW(),updated_at=NOW()
		FROM payments p WHERE sr.id=$1::uuid AND p.id=sr.payment_id AND p.initiated_by<>$5::uuid AND sr.status IN ('pending_review','on_hold','information_requested')
		RETURNING p.id::text,sr.status`, id, status, strings.TrimSpace(in.Reason), strings.TrimSpace(in.EvidenceReference), uid).Scan(&paymentID, &previousStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		write(w, http.StatusConflict, map[string]string{"error": "settlement is unavailable, already actioned, or not eligible for this reviewer"})
		return
	}
	if err != nil {
		fail(w)
		return
	}
	if err := audit(r, tx, uid, "settlement."+in.Action, "settlement_record", id, map[string]string{"reason": strings.TrimSpace(in.Reason), "evidence_reference": strings.TrimSpace(in.EvidenceReference), "payment_id": paymentID}); err != nil {
		fail(w)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		fail(w)
		return
	}
	note := "Settlement review recorded. Approval does not prove external funds settled; provider evidence is not integrated."
	write(w, http.StatusOK, map[string]string{"id": id, "status": previousStatus, "note": note})
}

func (h *Handler) taxRules(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT j.code,j.display_name,j.currency,j.enabled,r.rule_key,r.transaction_type,r.tax_basis,r.valid_from,r.valid_to,v.version,v.rate_basis_points,v.components,v.rounding_mode,v.active
		FROM tax_jurisdictions j LEFT JOIN tax_rules r ON r.jurisdiction_id=j.id LEFT JOIN tax_rule_versions v ON v.tax_rule_id=r.id
		ORDER BY j.code,r.rule_key,v.version DESC`)
	if err != nil {
		fail(w)
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var code, name, currency string
		var enabled bool
		var key, typ, basis, rounding *string
		var validFrom, validTo any
		var version, rate *int
		var components []byte
		var active *bool
		if err := rows.Scan(&code, &name, &currency, &enabled, &key, &typ, &basis, &validFrom, &validTo, &version, &rate, &components, &rounding, &active); err != nil {
			fail(w)
			return
		}
		var componentData any
		if len(components) > 0 {
			_ = json.Unmarshal(components, &componentData)
		}
		items = append(items, map[string]any{"jurisdiction": code, "display_name": name, "currency": currency, "enabled": enabled, "rule_key": key, "transaction_type": typ, "tax_basis": basis, "valid_from": validFrom, "valid_to": validTo, "version": version, "rate_basis_points": rate, "components": componentData, "rounding_mode": rounding, "active": active})
	}
	if rows.Err() != nil {
		fail(w)
		return
	}
	write(w, http.StatusOK, map[string]any{"tax_rules": items, "notice": "No tax is applied unless an enabled, applicable versioned rule exists."})
}

func (h *Handler) configureTaxRule(w http.ResponseWriter, r *http.Request) {
	uid, _ := middleware.UserID(r.Context())
	var in struct {
		JurisdictionCode    string             `json:"jurisdiction_code"`
		JurisdictionName    string             `json:"jurisdiction_name"`
		Currency            string             `json:"currency"`
		JurisdictionEnabled bool               `json:"jurisdiction_enabled"`
		RuleKey             string             `json:"rule_key"`
		TransactionType     string             `json:"transaction_type"`
		TaxBasis            string             `json:"tax_basis"`
		ValidFrom           string             `json:"valid_from"`
		ValidTo             string             `json:"valid_to"`
		RateBasisPoints     int64              `json:"rate_basis_points"`
		Components          []taxpkg.Component `json:"components"`
		RoundingMode        string             `json:"rounding_mode"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&in) != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	in.JurisdictionCode = strings.ToUpper(strings.TrimSpace(in.JurisdictionCode))
	in.JurisdictionName = strings.TrimSpace(in.JurisdictionName)
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	in.RuleKey, in.TransactionType = strings.TrimSpace(in.RuleKey), strings.TrimSpace(in.TransactionType)
	in.ValidFrom, in.ValidTo = strings.TrimSpace(in.ValidFrom), strings.TrimSpace(in.ValidTo)
	from, err := time.Parse("2006-01-02", in.ValidFrom)
	if err != nil || len(in.JurisdictionCode) < 2 || len(in.JurisdictionCode) > 32 || in.JurisdictionName == "" || len(in.JurisdictionName) > 120 || len(in.Currency) != 3 || in.RuleKey == "" || len(in.RuleKey) > 80 || in.TransactionType == "" || len(in.TransactionType) > 80 || (in.TaxBasis != "service_fee" && in.TaxBasis != "underlying_service" && in.TaxBasis != "none") || in.RateBasisPoints < 0 || in.RateBasisPoints > 100000 || (in.RoundingMode != "half_up" && in.RoundingMode != "half_even" && in.RoundingMode != "down") {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid jurisdiction or tax rule configuration"})
		return
	}
	var to any
	if in.ValidTo != "" {
		parsed, parseErr := time.Parse("2006-01-02", in.ValidTo)
		if parseErr != nil || parsed.Before(from) {
			write(w, http.StatusBadRequest, map[string]string{"error": "valid_to must be a date on or after valid_from"})
			return
		}
		to = parsed
	}
	var sum int64
	for _, component := range in.Components {
		if component.Code == "" || component.Label == "" || component.RateBasisPoints < 0 || component.RateBasisPoints > 100000 || sum > 100000-component.RateBasisPoints {
			write(w, http.StatusBadRequest, map[string]string{"error": "invalid tax component"})
			return
		}
		sum += component.RateBasisPoints
	}
	if (in.RateBasisPoints == 0 && len(in.Components) != 0) || (in.RateBasisPoints > 0 && sum != in.RateBasisPoints) || (in.TaxBasis == "none" && in.RateBasisPoints != 0) {
		write(w, http.StatusBadRequest, map[string]string{"error": "component rates must sum to the configured total; no-basis rules must have zero rate"})
		return
	}
	components, err := json.Marshal(in.Components)
	if err != nil {
		fail(w)
		return
	}
	tx, err := h.db.Begin(r.Context())
	if err != nil {
		fail(w)
		return
	}
	defer tx.Rollback(r.Context())
	var jurisdictionID string
	err = tx.QueryRow(r.Context(), `INSERT INTO tax_jurisdictions(code,display_name,currency,enabled) VALUES($1,$2,$3,$4)
		ON CONFLICT(code) DO UPDATE SET display_name=EXCLUDED.display_name,currency=EXCLUDED.currency,enabled=EXCLUDED.enabled RETURNING id::text`, in.JurisdictionCode, in.JurisdictionName, in.Currency, in.JurisdictionEnabled).Scan(&jurisdictionID)
	if err != nil {
		fail(w)
		return
	}
	var ruleID string
	err = tx.QueryRow(r.Context(), `INSERT INTO tax_rules(jurisdiction_id,rule_key,transaction_type,tax_basis,valid_from,valid_to)
		VALUES($1::uuid,$2,$3,$4,$5,$6) ON CONFLICT(jurisdiction_id,rule_key) DO UPDATE SET transaction_type=EXCLUDED.transaction_type,tax_basis=EXCLUDED.tax_basis,valid_from=EXCLUDED.valid_from,valid_to=EXCLUDED.valid_to RETURNING id::text`, jurisdictionID, in.RuleKey, in.TransactionType, in.TaxBasis, from, to).Scan(&ruleID)
	if err != nil {
		fail(w)
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE tax_rule_versions SET active=FALSE WHERE tax_rule_id=$1::uuid AND active`, ruleID); err != nil {
		fail(w)
		return
	}
	var version int
	if err := tx.QueryRow(r.Context(), `SELECT COALESCE(MAX(version),0)+1 FROM tax_rule_versions WHERE tax_rule_id=$1::uuid`, ruleID).Scan(&version); err != nil {
		fail(w)
		return
	}
	var versionID string
	err = tx.QueryRow(r.Context(), `INSERT INTO tax_rule_versions(tax_rule_id,version,rate_basis_points,components,rounding_mode,active,created_by)
		VALUES($1::uuid,$2,$3,$4::jsonb,$5,TRUE,$6::uuid) RETURNING id::text`, ruleID, version, in.RateBasisPoints, string(components), in.RoundingMode, uid).Scan(&versionID)
	if err != nil {
		fail(w)
		return
	}
	if err := audit(r, tx, uid, "tax_rule.configure", "tax_rule_version", versionID, map[string]any{"jurisdiction": in.JurisdictionCode, "rule_key": in.RuleKey, "version": version, "basis_points": in.RateBasisPoints, "tax_basis": in.TaxBasis}); err != nil {
		fail(w)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		fail(w)
		return
	}
	write(w, http.StatusCreated, map[string]any{"jurisdiction_code": in.JurisdictionCode, "rule_key": in.RuleKey, "version": version, "tax_rule_version_id": versionID, "notice": "Configuration stored. No rate was inferred or legally validated by Ledgerly."})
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
	// Match imported expenses to customer ledger debits. Exact matches use cents, currency, and day;
	// a one-cent/one-day near match is surfaced as a reviewer case rather than auto-accepted.
	_, err = tx.Exec(r.Context(), `INSERT INTO reconciliation_cases(run_id,account_id,external_transaction_id,journal_transaction_id,discrepancy_type,summary)
SELECT $1::uuid,pi.account_id,et.id,COALESCE(exact.journal_id,near.journal_id),
CASE WHEN et.status='pending' AND exact.journal_id IS NOT NULL THEN 'status_mismatch' WHEN dup.n>1 THEN 'duplicate_external' WHEN exact.journal_id IS NOT NULL THEN 'duplicate_external' WHEN near.journal_id IS NOT NULL THEN 'amount_mismatch' ELSE 'missing_internal' END,
CASE WHEN et.status='pending' AND exact.journal_id IS NOT NULL THEN 'External transaction is pending while a matching internal journal is posted.' WHEN dup.n>1 OR exact.journal_id IS NOT NULL THEN 'Multiple imported external records match this posted internal ledger transaction.' WHEN near.journal_id IS NOT NULL THEN 'Near match for review: external '||abs(et.amount)::text||' cents on '||et.transaction_date::text||'; internal '||near.amount::text||' cents posted on '||near.posted_on::text||'. Matching tolerance is at most one cent and one calendar day.' ELSE 'No posted internal transaction matches the external amount, currency, and date.' END
FROM external_transactions et JOIN external_bank_accounts eba ON eba.id=et.external_bank_account_id JOIN plaid_items pi ON pi.id=eba.plaid_item_id
LEFT JOIN LATERAL (SELECT jt.id journal_id FROM journal_transactions jt JOIN journal_entries je ON je.journal_transaction_id=jt.id JOIN ledger_accounts la ON la.id=je.ledger_account_id WHERE jt.status='posted' AND la.account_id=pi.account_id AND je.currency=et.currency AND je.amount=abs(et.amount) AND jt.created_at::date=et.transaction_date AND la.normal_balance<>je.direction ORDER BY jt.created_at LIMIT 1) exact ON TRUE
LEFT JOIN LATERAL (SELECT jt.id journal_id,je.amount,jt.created_at::date posted_on FROM journal_transactions jt JOIN journal_entries je ON je.journal_transaction_id=jt.id JOIN ledger_accounts la ON la.id=je.ledger_account_id WHERE jt.status='posted' AND la.account_id=pi.account_id AND je.currency=et.currency AND abs(je.amount-abs(et.amount))<=1 AND jt.created_at::date BETWEEN et.transaction_date-1 AND et.transaction_date+1 AND NOT (je.amount=abs(et.amount) AND jt.created_at::date=et.transaction_date) AND la.normal_balance<>je.direction ORDER BY abs(je.amount-abs(et.amount)),abs(jt.created_at::date-et.transaction_date),jt.created_at LIMIT 1) near ON TRUE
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
