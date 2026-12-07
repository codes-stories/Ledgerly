package operations

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

// ErrNotFound is returned when a requested entity does not exist.
var ErrNotFound = errors.New("not found")

// Read-only operations explorer: user search, account summaries, unified
// transaction history, transaction detail with relationships, and receiver
// settlement records. Every endpoint here is a GET; the operations route group
// rejects non-GET methods with HTTP 403 before any handler runs.

func maskAccountNumber(number string) string {
	number = strings.TrimSpace(number)
	if len(number) <= 4 {
		return "••••"
	}
	return "•••• " + number[len(number)-4:]
}

// users supports search by user ID, email, name, business name, account ID,
// account number, payment reference and journal reference.
func (h *Handler) users(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	rows, err := h.db.Query(r.Context(), `
		SELECT DISTINCT u.id::text,u.email,u.full_name,u.role,u.created_at,
			COALESCE(b.display_name,''),COALESCE(a.id::text,''),COALESCE(a.account_number,''),COALESCE(a.currency,'USD')
		FROM users u
		LEFT JOIN business_members bm ON bm.user_id=u.id
		LEFT JOIN businesses b ON b.id=bm.business_id
		LEFT JOIN accounts a ON a.business_id=bm.business_id
		WHERE $1='' OR u.id::text=$1 OR u.email ILIKE '%'||$1||'%' OR u.full_name ILIKE '%'||$1||'%'
			OR b.display_name ILIKE '%'||$1||'%' OR b.legal_name ILIKE '%'||$1||'%'
			OR a.id::text=$1 OR a.account_number ILIKE '%'||$1||'%'
			OR EXISTS(SELECT 1 FROM payments p WHERE p.reference ILIKE '%'||$1||'%' AND (p.account_id=a.id OR p.receiver_account_id=a.id))
			OR EXISTS(SELECT 1 FROM journal_transactions jt WHERE jt.reference=$1 AND EXISTS(
				SELECT 1 FROM journal_entries je JOIN ledger_accounts la ON la.id=je.ledger_account_id
				WHERE je.journal_transaction_id=jt.id AND la.account_id=a.id))
		ORDER BY u.created_at DESC LIMIT 200`, q)
	if err != nil {
		fail(w)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, email, name, role, business, accountID, accountNumber, currency string
		var created any
		if err := rows.Scan(&id, &email, &name, &role, &created, &business, &accountID, &accountNumber, &currency); err != nil {
			fail(w)
			return
		}
		out = append(out, map[string]any{"user_id": id, "email": email, "full_name": name, "role": role, "created_at": created,
			"business_name": business, "account_id": accountID, "account_number": maskAccountNumber(accountNumber), "currency": currency})
	}
	if rows.Err() != nil {
		fail(w)
		return
	}
	write(w, http.StatusOK, map[string]any{"users": out, "query": q})
}

// userAccounts returns the account-level summary for one user.
func (h *Handler) userAccounts(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "userID")
	rows, err := h.db.Query(r.Context(), `SELECT a.id::text,a.account_number,a.currency,a.status,a.created_at,b.id::text,b.display_name,
		COALESCE(SUM(je.amount) FILTER(WHERE je.direction=la.normal_balance),0)::bigint-COALESCE(SUM(je.amount) FILTER(WHERE je.direction<>la.normal_balance),0)::bigint AS ledger,
		COALESCE((SELECT SUM(hold.amount) FROM account_holds hold WHERE hold.account_id=a.id AND hold.status='active'),0)::bigint AS holds
		FROM accounts a
		JOIN business_members bm ON bm.business_id=a.business_id AND bm.user_id=$1::uuid AND bm.role='owner'
		JOIN businesses b ON b.id=a.business_id
		JOIN ledger_accounts la ON la.account_id=a.id
		LEFT JOIN journal_entries je ON je.ledger_account_id=la.id AND EXISTS(SELECT 1 FROM journal_transactions jt WHERE jt.id=je.journal_transaction_id AND jt.status='posted')
		GROUP BY a.id,b.id ORDER BY a.created_at`, userID)
	if err != nil {
		fail(w)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, number, currency, status, businessID, businessName string
		var created any
		var ledger, holds int64
		if err := rows.Scan(&id, &number, &currency, &status, &created, &businessID, &businessName, &ledger, &holds); err != nil {
			fail(w)
			return
		}
		out = append(out, map[string]any{"account_id": id, "account_number": maskAccountNumber(number), "currency": currency,
			"status": status, "created_at": created, "business_id": businessID, "business_name": businessName,
			"ledger_balance_cents": ledger, "active_holds_cents": holds, "available_balance_cents": ledger - holds})
	}
	if rows.Err() != nil {
		fail(w)
		return
	}
	write(w, http.StatusOK, map[string]any{"accounts": out})
}

// userDetail returns identity, business details, accounts and lifetime totals.
func (h *Handler) userDetail(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "userID")
	var id, email, name, role string
	var created any
	err := h.db.QueryRow(r.Context(), `SELECT id::text,email,full_name,role,created_at FROM users WHERE id=$1::uuid`, userID).
		Scan(&id, &email, &name, &role, &created)
	if errors.Is(err, pgx.ErrNoRows) {
		write(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	if err != nil {
		fail(w)
		return
	}
	businessRows, err := h.db.Query(r.Context(), `SELECT b.id::text,b.display_name,b.legal_name,b.status
		FROM business_members bm JOIN businesses b ON b.id=bm.business_id WHERE bm.user_id=$1::uuid ORDER BY b.created_at`, userID)
	if err != nil {
		fail(w)
		return
	}
	defer businessRows.Close()
	businesses := []map[string]any{}
	for businessRows.Next() {
		var bid, displayName, legalName, status string
		if err := businessRows.Scan(&bid, &displayName, &legalName, &status); err != nil {
			fail(w)
			return
		}
		businesses = append(businesses, map[string]any{"business_id": bid, "display_name": displayName, "legal_name": legalName, "status": status})
	}
	if err := businessRows.Err(); err != nil {
		fail(w)
		return
	}
	var incoming, outgoing, settled, returnedOut, returnedIn, taxes, fees int64
	err = h.db.QueryRow(r.Context(), `
		WITH acc AS (
			SELECT a.id FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id
			WHERE bm.user_id=$1::uuid AND bm.role='owner'
		)
		SELECT
			COALESCE((SELECT SUM(p.amount) FROM payments p WHERE p.receiver_account_id IN (SELECT id FROM acc) AND p.status='completed'),0)::bigint,
			COALESCE((SELECT SUM(p.amount) FROM payments p WHERE p.account_id IN (SELECT id FROM acc) AND p.status='completed'),0)::bigint,
			COALESCE((SELECT SUM(s.settlement_amount) FROM settlements s WHERE s.receiver_account_id IN (SELECT id FROM acc)),0)::bigint,
			COALESCE((SELECT SUM(r.amount) FROM payment_returns r WHERE r.returning_account_id IN (SELECT id FROM acc)),0)::bigint,
			COALESCE((SELECT SUM(r.amount) FROM payment_returns r WHERE r.sender_account_id IN (SELECT id FROM acc)),0)::bigint,
			COALESCE((SELECT SUM(tc.amount) FROM transaction_tax_components tc JOIN settlements s ON s.id=tc.settlement_id WHERE s.receiver_account_id IN (SELECT id FROM acc)),0)::bigint,
			COALESCE((SELECT SUM(fc.amount) FROM transaction_fee_components fc JOIN settlements s ON s.id=fc.settlement_id WHERE s.receiver_account_id IN (SELECT id FROM acc)),0)::bigint`, userID).Scan(&incoming, &outgoing, &settled, &returnedOut, &returnedIn, &taxes, &fees)
	if err != nil {
		fail(w)
		return
	}
	write(w, http.StatusOK, map[string]any{
		"user":       map[string]any{"user_id": id, "email": email, "full_name": name, "role": role, "created_at": created},
		"businesses": businesses,
		"totals": map[string]any{
			"total_incoming_cents":            incoming,
			"total_outgoing_cents":            outgoing,
			"total_settled_cents":             settled,
			"total_returned_to_senders_cents": returnedOut,
			"total_returns_received_cents":    returnedIn,
			"total_tax_cents":                 taxes,
			"total_fee_cents":                 fees,
		},
	})
}

type explorerRecord struct {
	RecordType     string `json:"record_type"`
	ID             string `json:"id"`
	Reference      string `json:"reference"`
	Relationship   string `json:"relationship"`
	Description    string `json:"description"`
	Amount         int64  `json:"amount_cents"`
	Direction      string `json:"direction"`
	Currency       string `json:"currency"`
	Status         string `json:"status"`
	RelatedPayment string `json:"related_payment_reference,omitempty"`
	JournalID      string `json:"journal_transaction_id,omitempty"`
	Settled        int64  `json:"settled_cents,omitempty"`
	Returned       int64  `json:"returned_cents,omitempty"`
	CreatedAt      any    `json:"created_at"`
}

// userTransactions merges journal, payment, settlement, return and card records
// for one user into a single chronological history.
func (h *Handler) userTransactions(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "userID")
	accountRows, err := h.db.Query(r.Context(), `SELECT a.id::text FROM accounts a
		JOIN business_members bm ON bm.business_id=a.business_id AND bm.user_id=$1::uuid AND bm.role='owner'`, userID)
	if err != nil {
		fail(w)
		return
	}
	defer accountRows.Close()
	accounts := []string{}
	for accountRows.Next() {
		var id string
		if err := accountRows.Scan(&id); err != nil {
			fail(w)
			return
		}
		accounts = append(accounts, id)
	}
	if err := accountRows.Err(); err != nil {
		fail(w)
		return
	}
	if len(accounts) == 0 {
		write(w, http.StatusOK, map[string]any{"transactions": []any{}, "accounts": accounts})
		return
	}
	records := []explorerRecord{}

	// Journal postings, aggregated per account so direction is meaningful.
	journalRows, err := h.db.Query(r.Context(), `SELECT jt.id::text,jt.reference,jt.transaction_type,jt.description,jt.status,jt.created_at,
		la.account_id::text,
		SUM(CASE WHEN je.direction=la.normal_balance THEN je.amount ELSE -je.amount END)::bigint,MIN(je.currency)
		FROM journal_transactions jt
		JOIN journal_entries je ON je.journal_transaction_id=jt.id
		JOIN ledger_accounts la ON la.id=je.ledger_account_id
		WHERE la.account_id = ANY($1::uuid[]) AND jt.status='posted'
		GROUP BY jt.id,la.account_id ORDER BY jt.created_at DESC LIMIT 200`, accounts)
	if err != nil {
		fail(w)
		return
	}
	defer journalRows.Close()
	journalIDs := []string{}
	for journalRows.Next() {
		var id, reference, txType, description, status, accountID, currency string
		var created any
		var net int64
		if err := journalRows.Scan(&id, &reference, &txType, &description, &status, &created, &accountID, &net, &currency); err != nil {
			fail(w)
			return
		}
		direction := "credit"
		if net < 0 {
			direction = "debit"
		}
		records = append(records, explorerRecord{RecordType: "journal", ID: id, Reference: reference,
			Relationship: txType, Description: description, Amount: abs64(net), Direction: direction,
			Currency: currency, Status: status, JournalID: id, CreatedAt: created})
		journalIDs = append(journalIDs, id)
	}
	if err := journalRows.Err(); err != nil {
		fail(w)
		return
	}
	// Link journals to payment references where one exists.
	if len(journalIDs) > 0 {
		linkRows, err := h.db.Query(r.Context(), `SELECT jt.id::text,p.reference FROM payments p
			JOIN journal_transactions jt ON jt.id=p.journal_transaction_id OR jt.id=p.return_journal_transaction_id
			WHERE jt.id = ANY($1::uuid[])`, journalIDs)
		if err != nil {
			fail(w)
			return
		}
		links := map[string]string{}
		for linkRows.Next() {
			var journalID, paymentReference string
			if err := linkRows.Scan(&journalID, &paymentReference); err != nil {
				linkRows.Close()
				fail(w)
				return
			}
			links[journalID] = paymentReference
		}
		linkRows.Close()
		for i := range records {
			if records[i].RecordType == "journal" {
				if ref, ok := links[records[i].ID]; ok {
					records[i].RelatedPayment = ref
				}
			}
		}
	}

	paymentRows, err := h.db.Query(r.Context(), `SELECT p.id::text,p.reference,p.amount,p.currency,p.status,p.created_at,
		p.settled_amount,p.returned_amount,p.account_id::text,COALESCE(p.receiver_account_id::text,''),p.recipient_name
		FROM payments p WHERE p.account_id = ANY($1::uuid[]) OR p.receiver_account_id = ANY($1::uuid[])
		ORDER BY p.created_at DESC LIMIT 200`, accounts)
	if err != nil {
		fail(w)
		return
	}
	defer paymentRows.Close()
	for paymentRows.Next() {
		var id, reference, currency, status, senderAccount, receiverAccount, recipientName string
		var amount, settled, returned int64
		var created any
		if err := paymentRows.Scan(&id, &reference, &amount, &currency, &status, &created, &settled, &returned, &senderAccount, &receiverAccount, &recipientName); err != nil {
			fail(w)
			return
		}
		relationship, direction := "money_sent", "out"
		if contains(accounts, receiverAccount) {
			relationship, direction = "money_received", "in"
		}
		records = append(records, explorerRecord{RecordType: "payment", ID: id, Reference: reference,
			Relationship: relationship, Description: "Payment " + reference + " · " + recipientName,
			Amount: amount, Direction: direction, Currency: currency, Status: status,
			RelatedPayment: reference, Settled: settled, Returned: returned, CreatedAt: created})
	}
	if err := paymentRows.Err(); err != nil {
		fail(w)
		return
	}

	settlementRows, err := h.db.Query(r.Context(), `SELECT s.id::text,s.settlement_reference,s.settlement_amount,s.returned_amount,s.currency,s.status,s.created_at,p.reference
		FROM settlements s JOIN payments p ON p.id=s.payment_id
		WHERE s.receiver_account_id = ANY($1::uuid[]) ORDER BY s.created_at DESC LIMIT 200`, accounts)
	if err != nil {
		fail(w)
		return
	}
	defer settlementRows.Close()
	for settlementRows.Next() {
		var id, reference, currency, status, paymentReference string
		var amount, returned int64
		var created any
		if err := settlementRows.Scan(&id, &reference, &amount, &returned, &currency, &status, &created, &paymentReference); err != nil {
			fail(w)
			return
		}
		records = append(records, explorerRecord{RecordType: "settlement", ID: id, Reference: reference,
			Relationship: "settlement_allocation", Description: "Settlement allocation of received payment",
			Amount: amount, Direction: "internal", Currency: currency, Status: status,
			RelatedPayment: paymentReference, Returned: returned, CreatedAt: created})
	}
	if err := settlementRows.Err(); err != nil {
		fail(w)
		return
	}

	returnRows, err := h.db.Query(r.Context(), `SELECT r.id::text,r.reference,r.amount,r.currency,r.created_at,p.reference,
		r.returning_account_id::text,r.sender_account_id::text
		FROM payment_returns r JOIN payments p ON p.id=r.payment_id
		WHERE r.returning_account_id = ANY($1::uuid[]) OR r.sender_account_id = ANY($1::uuid[])
		ORDER BY r.created_at DESC LIMIT 200`, accounts)
	if err != nil {
		fail(w)
		return
	}
	defer returnRows.Close()
	for returnRows.Next() {
		var id, reference, currency, paymentReference, returningAccount, senderAccount string
		var amount int64
		var created any
		if err := returnRows.Scan(&id, &reference, &amount, &currency, &created, &paymentReference, &returningAccount, &senderAccount); err != nil {
			fail(w)
			return
		}
		relationship, direction := "return_received", "in"
		if contains(accounts, returningAccount) {
			relationship, direction = "return_to_sender", "out"
		}
		records = append(records, explorerRecord{RecordType: "return", ID: id, Reference: reference,
			Relationship: relationship, Description: "Return of unsettled remainder",
			Amount: amount, Direction: direction, Currency: currency, Status: "completed",
			RelatedPayment: paymentReference, CreatedAt: created})
	}
	if err := returnRows.Err(); err != nil {
		fail(w)
		return
	}

	cardRows, err := h.db.Query(r.Context(), `SELECT ct.id::text,ct.status,ct.authorized_amount,ct.settled_amount,ct.currency,ct.created_at,ct.merchant
		FROM card_transactions ct WHERE ct.account_id = ANY($1::uuid[]) ORDER BY ct.created_at DESC LIMIT 200`, accounts)
	if err != nil {
		fail(w)
		return
	}
	defer cardRows.Close()
	for cardRows.Next() {
		var id, status, currency, merchant string
		var authorized, settled int64
		var created any
		if err := cardRows.Scan(&id, &status, &authorized, &settled, &currency, &created, &merchant); err != nil {
			fail(w)
			return
		}
		relationship := "card_authorization"
		amount, direction := authorized, "out"
		switch status {
		case "settled":
			relationship, amount = "card_settlement", settled
		case "reversed":
			relationship, amount, direction = "card_reversal", settled, "in"
		case "declined":
			relationship, direction = "card_declined", "internal"
		}
		records = append(records, explorerRecord{RecordType: "card_transaction", ID: id, Reference: id,
			Relationship: relationship, Description: "Card · " + merchant, Amount: amount, Direction: direction,
			Currency: currency, Status: status, CreatedAt: created})
	}
	if err := cardRows.Err(); err != nil {
		fail(w)
		return
	}

	sort.SliceStable(records, func(i, j int) bool {
		return recordTime(records[i].CreatedAt).After(recordTime(records[j].CreatedAt))
	})
	if len(records) > 250 {
		records = records[:250]
	}
	write(w, http.StatusOK, map[string]any{"transactions": records, "accounts": accounts})
}

// transactionDetail returns a journal transaction with entries, related
// financial records, persisted relationships and payment event history.
func (h *Handler) transactionDetail(w http.ResponseWriter, r *http.Request) {
	journalID := chi.URLParam(r, "transactionID")
	var reference, txType, description, status string
	var createdAt, postedAt any
	err := h.db.QueryRow(r.Context(), `SELECT id::text,reference,transaction_type,description,status,created_at,posted_at
		FROM journal_transactions WHERE id=$1::uuid`, journalID).
		Scan(&journalID, &reference, &txType, &description, &status, &createdAt, &postedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		write(w, http.StatusNotFound, map[string]string{"error": "transaction not found"})
		return
	}
	if err != nil {
		fail(w)
		return
	}
	entryRows, err := h.db.Query(r.Context(), `SELECT je.id::text,la.id::text,COALESCE(la.name,''),COALESCE(la.code,''),la.account_type,
		la.normal_balance,je.direction,je.amount,je.currency,COALESCE(a.id::text,''),COALESCE(a.account_number,'')
		FROM journal_entries je
		JOIN ledger_accounts la ON la.id=je.ledger_account_id
		LEFT JOIN accounts a ON a.id=la.account_id
		WHERE je.journal_transaction_id=$1::uuid ORDER BY je.id`, journalID)
	if err != nil {
		fail(w)
		return
	}
	defer entryRows.Close()
	entries := []map[string]any{}
	var debit, credit int64
	for entryRows.Next() {
		var entryID, ledgerID, ledgerName, ledgerCode, accountType, normalBalance, direction, currency string
		var amount int64
		var accountID, accountNumber string
		if err := entryRows.Scan(&entryID, &ledgerID, &ledgerName, &ledgerCode, &accountType, &normalBalance, &direction, &amount, &currency, &accountID, &accountNumber); err != nil {
			fail(w)
			return
		}
		if direction == "debit" {
			debit += amount
		} else {
			credit += amount
		}
		entries = append(entries, map[string]any{"entry_id": entryID, "ledger_account_id": ledgerID, "ledger_account_name": ledgerName,
			"ledger_account_code": ledgerCode, "account_type": accountType, "normal_balance": normalBalance,
			"account_id": accountID, "account_number": maskAccountNumber(accountNumber),
			"direction": direction, "amount_cents": amount, "currency": currency})
	}
	if err := entryRows.Err(); err != nil {
		fail(w)
		return
	}
	related := map[string]any{}
	var paymentID *string
	err = h.db.QueryRow(r.Context(), `SELECT id::text FROM payments WHERE journal_transaction_id=$1::uuid OR return_journal_transaction_id=$1::uuid LIMIT 1`, journalID).Scan(&paymentID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(w)
		return
	}
	if paymentID != nil {
		detail, err := h.paymentDetail(r.Context(), *paymentID)
		if err != nil {
			fail(w)
			return
		}
		if inner, ok := detail["payment"]; ok {
			related["payment"] = inner
		}
	}
	var returnID *string
	err = h.db.QueryRow(r.Context(), `SELECT id::text FROM payment_returns WHERE journal_transaction_id=$1::uuid LIMIT 1`, journalID).Scan(&returnID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(w)
		return
	}
	if returnID != nil {
		row := h.db.QueryRow(r.Context(), `SELECT r.id::text,r.reference,r.amount,r.currency,r.created_at,p.reference,r.settlement_id::text
			FROM payment_returns r JOIN payments p ON p.id=r.payment_id WHERE r.id=$1::uuid`, *returnID)
		var id, reference, currency, paymentReference string
		var amount int64
		var created any
		var settlementID *string
		if err := row.Scan(&id, &reference, &amount, &currency, &created, &paymentReference, &settlementID); err != nil {
			fail(w)
			return
		}
		related["return"] = map[string]any{"id": id, "reference": reference, "amount_cents": amount, "currency": currency,
			"created_at": created, "payment_reference": paymentReference, "settlement_id": settlementID}
	}
	var settlementID *string
	err = h.db.QueryRow(r.Context(), `SELECT id::text FROM settlements WHERE return_journal_transaction_id=$1::uuid LIMIT 1`, journalID).Scan(&settlementID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(w)
		return
	}
	if settlementID != nil {
		row := h.db.QueryRow(r.Context(), `SELECT s.id::text,s.settlement_reference,s.settlement_amount,s.returned_amount,s.currency,s.created_at,p.reference
			FROM settlements s JOIN payments p ON p.id=s.payment_id WHERE s.id=$1::uuid`, *settlementID)
		var id, reference, currency, paymentReference string
		var amount, returned int64
		var created any
		if err := row.Scan(&id, &reference, &amount, &returned, &currency, &created, &paymentReference); err != nil {
			fail(w)
			return
		}
		related["settlement"] = map[string]any{"id": id, "settlement_reference": reference, "settlement_amount_cents": amount,
			"returned_amount_cents": returned, "currency": currency, "created_at": created, "payment_reference": paymentReference}
	}
	var cardID *string
	err = h.db.QueryRow(r.Context(), `SELECT id::text FROM card_transactions WHERE settlement_journal_transaction_id=$1::uuid OR reversal_journal_transaction_id=$1::uuid LIMIT 1`, journalID).Scan(&cardID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(w)
		return
	}
	if cardID != nil {
		related["card_transaction_id"] = *cardID
	}

	relationshipRows, err := h.db.Query(r.Context(), `SELECT source_type,source_id::text,target_type,target_id::text,relationship,created_at
		FROM transaction_relationships
		WHERE (source_type='journal_transaction' AND source_id=$1::uuid) OR (target_type='journal_transaction' AND target_id=$1::uuid)
		ORDER BY created_at`, journalID)
	if err != nil {
		fail(w)
		return
	}
	defer relationshipRows.Close()
	relationships := []map[string]any{}
	for relationshipRows.Next() {
		var sourceType, sourceID, targetType, targetID, relationship string
		var created any
		if err := relationshipRows.Scan(&sourceType, &sourceID, &targetType, &targetID, &relationship, &created); err != nil {
			fail(w)
			return
		}
		relationships = append(relationships, map[string]any{"source_type": sourceType, "source_id": sourceID,
			"target_type": targetType, "target_id": targetID, "relationship": relationship, "created_at": created})
	}
	if err := relationshipRows.Err(); err != nil {
		fail(w)
		return
	}
	// Relationships anchored on the related payment expose the full parent/child history.
	if paymentID != nil {
		paymentRelationRows, err := h.db.Query(r.Context(), `SELECT source_type,source_id::text,target_type,target_id::text,relationship,created_at
			FROM transaction_relationships
			WHERE (source_type='payment' AND source_id=$1::uuid) OR (target_type='payment' AND target_id=$1::uuid)
			ORDER BY created_at`, *paymentID)
		if err != nil {
			fail(w)
			return
		}
		for paymentRelationRows.Next() {
			var sourceType, sourceID, targetType, targetID, relationship string
			var created any
			if err := paymentRelationRows.Scan(&sourceType, &sourceID, &targetType, &targetID, &relationship, &created); err != nil {
				paymentRelationRows.Close()
				fail(w)
				return
			}
			relationships = append(relationships, map[string]any{"source_type": sourceType, "source_id": sourceID,
				"target_type": targetType, "target_id": targetID, "relationship": relationship, "created_at": created})
		}
		paymentRelationRows.Close()
	}
	history := []map[string]any{}
	if paymentID != nil {
		eventRows, err := h.db.Query(r.Context(), `SELECT pe.provider_event_id,pe.event_type,pe.created_at FROM payment_events pe
			WHERE pe.payment_id=$1::uuid ORDER BY pe.created_at`, *paymentID)
		if err != nil {
			fail(w)
			return
		}
		for eventRows.Next() {
			var eventID, eventType string
			var created any
			if err := eventRows.Scan(&eventID, &eventType, &created); err != nil {
				eventRows.Close()
				fail(w)
				return
			}
			history = append(history, map[string]any{"source": "payment_event", "event_id": eventID,
				"event_type": eventType, "created_at": created})
		}
		eventRows.Close()
	}
	write(w, http.StatusOK, map[string]any{
		"transaction": map[string]any{"id": journalID, "reference": reference, "transaction_type": txType,
			"description": description, "status": status, "created_at": createdAt, "posted_at": postedAt,
			"debit_cents": debit, "credit_cents": credit},
		"entries":       entries,
		"related":       related,
		"relationships": relationships,
		"history":       history,
	})
}

// paymentDetail returns a payment with its settlements, returns and relationships.
func (h *Handler) paymentDetail(ctx context.Context, paymentID string) (map[string]any, error) {
	var id, reference, description, status, currency, senderName, senderNumber, recipientName, recipientNumber, senderAccount, receiverAccount string
	var amount, settled, returned int64
	var createdAt, completedAt any
	err := h.db.QueryRow(ctx, `SELECT p.id::text,p.reference,p.purpose,p.status,p.amount,p.currency,p.settled_amount,p.returned_amount,
		COALESCE(su.full_name,''),COALESCE(sa.account_number,''),p.recipient_name,COALESCE(ra.account_number,''),
		p.account_id::text,COALESCE(p.receiver_account_id::text,''),p.created_at,p.completed_at
		FROM payments p
		LEFT JOIN users su ON su.id=p.initiated_by
		LEFT JOIN accounts sa ON sa.id=p.account_id
		LEFT JOIN accounts ra ON ra.id=p.receiver_account_id
		WHERE p.id=$1::uuid`, paymentID).
		Scan(&id, &reference, &description, &status, &amount, &currency, &settled, &returned,
			&senderName, &senderNumber, &recipientName, &recipientNumber,
			&senderAccount, &receiverAccount, &createdAt, &completedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	settlementRows, err := h.db.Query(ctx, `SELECT s.id::text,s.settlement_reference,s.settlement_amount,s.returned_amount,s.currency,s.status,
		s.tax_amount,s.fee_amount,s.created_at,p.reference,COALESCE(ra.account_number,'')
		FROM settlements s JOIN payments p ON p.id=s.payment_id
		LEFT JOIN accounts ra ON ra.id=s.receiver_account_id
		WHERE s.payment_id=$1::uuid ORDER BY s.created_at`, paymentID)
	if err != nil {
		return nil, err
	}
	defer settlementRows.Close()
	settlements := []map[string]any{}
	for settlementRows.Next() {
		var sid, sreference, scurrency, sstatus, paymentReference, receiverNumber string
		var samount, sreturned, stax, sfee int64
		var screated any
		if err := settlementRows.Scan(&sid, &sreference, &samount, &sreturned, &scurrency, &sstatus, &stax, &sfee,
			&screated, &paymentReference, &receiverNumber); err != nil {
			return nil, err
		}
		settlements = append(settlements, map[string]any{"id": sid, "settlement_reference": sreference,
			"settlement_amount_cents": samount, "returned_amount_cents": sreturned, "currency": scurrency,
			"status": sstatus, "tax_total_cents": stax, "fee_total_cents": sfee, "created_at": screated,
			"payment_reference": paymentReference,
			"receiver_account_number": maskAccountNumber(receiverNumber)})
	}
	if err := settlementRows.Err(); err != nil {
		return nil, err
	}
	returnRows, err := h.db.Query(ctx, `SELECT r.id::text,r.reference,r.amount,r.currency,r.created_at,p.reference,r.journal_transaction_id::text
		FROM payment_returns r JOIN payments p ON p.id=r.payment_id
		WHERE r.payment_id=$1::uuid ORDER BY r.created_at`, paymentID)
	if err != nil {
		return nil, err
	}
	defer returnRows.Close()
	returns := []map[string]any{}
	for returnRows.Next() {
		var rid, rreference, rcurrency, paymentReference, retJournalID string
		var amountCents int64
		var rcreated any
		if err := returnRows.Scan(&rid, &rreference, &amountCents, &rcurrency, &rcreated, &paymentReference, &retJournalID); err != nil {
			return nil, err
		}
		returns = append(returns, map[string]any{"id": rid, "reference": rreference, "amount_cents": amountCents,
			"currency": rcurrency, "created_at": rcreated, "payment_reference": paymentReference,
			"journal_transaction_id": retJournalID})
	}
	if err := returnRows.Err(); err != nil {
		return nil, err
	}
	relationshipRows, err := h.db.Query(ctx, `SELECT source_type,source_id::text,target_type,target_id::text,relationship,created_at
		FROM transaction_relationships
		WHERE (source_type='payment' AND source_id=$1::uuid) OR (target_type='payment' AND target_id=$1::uuid)
		ORDER BY created_at`, paymentID)
	if err != nil {
		return nil, err
	}
	defer relationshipRows.Close()
	relationships := []map[string]any{}
	for relationshipRows.Next() {
		var sourceType, sourceID, targetType, targetID, relationship string
		var created any
		if err := relationshipRows.Scan(&sourceType, &sourceID, &targetType, &targetID, &relationship, &created); err != nil {
			return nil, err
		}
		relationships = append(relationships, map[string]any{"source_type": sourceType, "source_id": sourceID,
			"target_type": targetType, "target_id": targetID, "relationship": relationship, "created_at": created})
	}
	if err := relationshipRows.Err(); err != nil {
		return nil, err
	}
	return map[string]any{
		"payment": map[string]any{"id": id, "reference": reference, "description": description, "status": status,
			"amount_cents": amount, "currency": currency, "settled_cents": settled, "returned_cents": returned,
			"sender_name": senderName, "sender_account_number": maskAccountNumber(senderNumber),
			"recipient_name": recipientName, "recipient_account_number": maskAccountNumber(recipientNumber),
			"sender_account_id": senderAccount, "receiver_account_id": receiverAccount,
			"created_at": createdAt, "completed_at": completedAt},
		"settlements":   settlements,
		"returns":       returns,
		"relationships": relationships,
	}, nil
}

func contains(items []string, value string) bool {
	for _, item := range items {
		if item == value && value != "" {
			return true
		}
	}
	return false
}

func abs64(value int64) int64 {
	if value < 0 {
		return -value
	}
	return value
}

func recordTime(value any) time.Time {
	switch typed := value.(type) {
	case time.Time:
		return typed
	case *time.Time:
		if typed == nil {
			return time.Time{}
		}
		return *typed
	default:
		return time.Time{}
	}
}
