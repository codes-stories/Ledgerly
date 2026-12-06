package card

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound      = errors.New("card or account not found")
	ErrInsufficient  = errors.New("insufficient available funds")
	ErrEventConflict = errors.New("provider event id conflict")
	ErrInvalidState  = errors.New("invalid card transaction state")
)

type Service struct{ db *pgxpool.Pool }

func New(db *pgxpool.Pool) *Service { return &Service{db: db} }

type Card struct {
	ID        string `json:"id"`
	AccountID string `json:"account_id"`
	Last4     string `json:"last4"`
	Status    string `json:"status"`
}

type CardTransaction struct {
	ID                string `json:"id"`
	CardID            string `json:"card_id"`
	AccountID         string `json:"account_id"`
	Merchant          string `json:"merchant"`
	AuthorizedAmount  int64  `json:"authorized_amount_cents"`
	SettledAmount     int64  `json:"settled_amount_cents"`
	SettlementJournal string `json:"settlement_journal_transaction_id,omitempty"`
	ReversalJournal   string `json:"reversal_journal_transaction_id,omitempty"`
	Currency          string `json:"currency"`
	Status            string `json:"status"`
	ActiveHold        int64  `json:"active_hold_cents"`
	Duplicate         bool   `json:"duplicate,omitempty"`
}

func (s *Service) CreateCard(ctx context.Context, user, account string) (Card, error) {
	var out Card
	last4, err := newLast4()
	if err != nil {
		return out, err
	}
	err = s.db.QueryRow(ctx, `INSERT INTO cards(account_id,last4)
		SELECT a.id,$3 FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id
		WHERE a.id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner' AND a.status='active'
		RETURNING id::text,account_id::text,last4,status`, account, user, last4).Scan(&out.ID, &out.AccountID, &out.Last4, &out.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	return out, err
}

func (s *Service) ListCards(ctx context.Context, user, account string) ([]Card, error) {
	rows, err := s.db.Query(ctx, `SELECT c.id::text,c.account_id::text,c.last4,c.status FROM cards c
		JOIN accounts a ON a.id=c.account_id JOIN business_members bm ON bm.business_id=a.business_id
		WHERE a.id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner' ORDER BY c.created_at`, account, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Card{}
	for rows.Next() {
		var item Card
		if err := rows.Scan(&item.ID, &item.AccountID, &item.Last4, &item.Status); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Service) SetCardStatus(ctx context.Context, user, account, cardID, status string) (Card, error) {
	var card Card
	if status != "active" && status != "frozen" {
		return card, fmt.Errorf("card status must be active or frozen")
	}
	err := s.db.QueryRow(ctx, `UPDATE cards c SET status=$4,updated_at=NOW()
		FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id
		WHERE c.id=$1::uuid AND c.account_id=$2::uuid AND a.id=c.account_id AND bm.user_id=$3::uuid AND bm.role='owner'
		RETURNING c.id::text,c.account_id::text,c.last4,c.status`, cardID, account, user, status).
		Scan(&card.ID, &card.AccountID, &card.Last4, &card.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return card, ErrNotFound
	}
	return card, err
}

func (s *Service) ListTransactions(ctx context.Context, user, account string) ([]CardTransaction, error) {
	rows, err := s.db.Query(ctx, `SELECT ct.id::text,ct.card_id::text,ct.account_id::text,ct.merchant,ct.authorized_amount,ct.settled_amount,
		COALESCE(ct.settlement_journal_transaction_id::text,''),COALESCE(ct.reversal_journal_transaction_id::text,''),ct.currency,ct.status,
		COALESCE((SELECT SUM(h.amount) FROM account_holds h WHERE h.card_transaction_id=ct.id AND h.status='active'),0)::bigint
		FROM card_transactions ct JOIN accounts a ON a.id=ct.account_id JOIN business_members bm ON bm.business_id=a.business_id
		WHERE ct.account_id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner' ORDER BY ct.created_at DESC LIMIT 100`, account, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CardTransaction{}
	for rows.Next() {
		var item CardTransaction
		if err := rows.Scan(&item.ID, &item.CardID, &item.AccountID, &item.Merchant, &item.AuthorizedAmount, &item.SettledAmount, &item.SettlementJournal, &item.ReversalJournal, &item.Currency, &item.Status, &item.ActiveHold); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Service) Authorize(ctx context.Context, user, account, cardID, eventID, merchant string, amount int64) (CardTransaction, error) {
	var out CardTransaction
	merchant = strings.TrimSpace(merchant)
	if amount <= 0 || amount > 100_000_000 || len(eventID) < 8 || len(eventID) > 200 || merchant == "" || len(merchant) > 120 {
		return out, fmt.Errorf("valid provider_event_id, merchant, and positive amount_cents are required")
	}
	requestHash := hashRequest("authorization", account, cardID, merchant, amount)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	var lockedAccount string
	err = tx.QueryRow(ctx, `SELECT a.id::text FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id
		JOIN cards c ON c.account_id=a.id WHERE a.id=$1::uuid AND c.id=$2::uuid AND bm.user_id=$3::uuid
		AND bm.role='owner' AND a.status='active' AND c.status='active' FOR UPDATE OF a`, account, cardID, user).Scan(&lockedAccount)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if replay, found, err := eventReplay(ctx, tx, eventID, "authorization", requestHash); err != nil || found {
		if err != nil {
			return out, err
		}
		if err := tx.Commit(ctx); err != nil {
			return out, err
		}
		return replay, nil
	}
	var liability string
	var balance, holds int64
	err = tx.QueryRow(ctx, `SELECT la.id::text FROM ledger_accounts la WHERE la.account_id=$1::uuid AND la.account_type='liability'`, account).Scan(&liability)
	if err != nil {
		return out, err
	}
	err = tx.QueryRow(ctx, `SELECT COALESCE(SUM(CASE WHEN je.direction=la.normal_balance THEN je.amount ELSE -je.amount END),0)::bigint
		FROM ledger_accounts la LEFT JOIN journal_entries je ON je.ledger_account_id=la.id
		LEFT JOIN journal_transactions jt ON jt.id=je.journal_transaction_id AND jt.status='posted'
		WHERE la.id=$1::uuid AND (je.id IS NULL OR jt.id IS NOT NULL)`, liability).Scan(&balance)
	if err != nil {
		return out, err
	}
	if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0)::bigint FROM account_holds WHERE account_id=$1::uuid AND status='active'`, account).Scan(&holds); err != nil {
		return out, err
	}
	status := "authorized"
	if balance-holds < amount {
		status = "declined"
	}
	err = tx.QueryRow(ctx, `INSERT INTO card_transactions(card_id,account_id,merchant,authorized_amount,status)
		VALUES($1::uuid,$2::uuid,$3,$4,$5) RETURNING id::text,card_id::text,account_id::text,merchant,authorized_amount,settled_amount,currency,status`, cardID, account, merchant, amount, status).
		Scan(&out.ID, &out.CardID, &out.AccountID, &out.Merchant, &out.AuthorizedAmount, &out.SettledAmount, &out.Currency, &out.Status)
	if err != nil {
		return out, err
	}
	if status == "authorized" {
		if _, err := tx.Exec(ctx, `INSERT INTO account_holds(account_id,card_transaction_id,amount,currency,status) VALUES($1::uuid,$2::uuid,$3,'USD','active')`, account, out.ID, amount); err != nil {
			return out, err
		}
		out.ActiveHold = amount
	}
	if _, err := tx.Exec(ctx, `INSERT INTO card_events(card_transaction_id,provider_event_id,event_type,request_hash) VALUES($1::uuid,$2,'authorization',$3)`, out.ID, eventID, requestHash); err != nil {
		return out, err
	}
	if err := tx.Commit(ctx); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Service) Settle(ctx context.Context, user, account, transaction, eventID string, amount int64) (CardTransaction, error) {
	return s.complete(ctx, user, account, transaction, eventID, amount, "settlement")
}

func (s *Service) Reverse(ctx context.Context, user, account, transaction, eventID string) (CardTransaction, error) {
	return s.complete(ctx, user, account, transaction, eventID, 0, "reversal")
}

// Cancel releases an un-settled authorization hold without posting a journal.
func (s *Service) Cancel(ctx context.Context, user, account, transaction, eventID string) (CardTransaction, error) {
	var out CardTransaction
	if len(eventID) < 8 || len(eventID) > 200 {
		return out, fmt.Errorf("valid provider_event_id is required")
	}
	requestHash := hashRequest("cancellation", account, transaction)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `SELECT ct.id::text,ct.card_id::text,ct.account_id::text,ct.merchant,ct.authorized_amount,ct.settled_amount,COALESCE(ct.settlement_journal_transaction_id::text,''),COALESCE(ct.reversal_journal_transaction_id::text,''),ct.currency,ct.status
		FROM card_transactions ct JOIN accounts a ON a.id=ct.account_id
		JOIN business_members bm ON bm.business_id=a.business_id
		WHERE ct.id=$1::uuid AND ct.account_id=$2::uuid AND bm.user_id=$3::uuid AND bm.role='owner'
		FOR UPDATE OF a,ct`, transaction, account, user).Scan(&out.ID, &out.CardID, &out.AccountID, &out.Merchant, &out.AuthorizedAmount, &out.SettledAmount, &out.SettlementJournal, &out.ReversalJournal, &out.Currency, &out.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if replay, found, err := eventReplay(ctx, tx, eventID, "cancellation", requestHash); err != nil || found {
		if err != nil {
			return out, err
		}
		if err := tx.Commit(ctx); err != nil {
			return out, err
		}
		return replay, nil
	}
	if out.Status != "authorized" {
		return out, ErrInvalidState
	}
	if _, err := tx.Exec(ctx, `UPDATE account_holds SET status='released',released_at=NOW() WHERE card_transaction_id=$1::uuid AND status='active'`, transaction); err != nil {
		return out, err
	}
	if _, err := tx.Exec(ctx, `UPDATE card_transactions SET status='cancelled',updated_at=NOW() WHERE id=$1::uuid`, transaction); err != nil {
		return out, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO card_events(card_transaction_id,provider_event_id,event_type,request_hash) VALUES($1::uuid,$2,'cancellation',$3)`, transaction, eventID, requestHash); err != nil {
		return out, err
	}
	if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0)::bigint FROM account_holds WHERE card_transaction_id=$1::uuid AND status='active'`, transaction).Scan(&out.ActiveHold); err != nil {
		return out, err
	}
	out.Status = "cancelled"
	if err := tx.Commit(ctx); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Service) complete(ctx context.Context, user, account, transaction, eventID string, amount int64, eventType string) (CardTransaction, error) {
	var out CardTransaction
	if len(eventID) < 8 || len(eventID) > 200 || (eventType == "settlement" && amount <= 0) {
		return out, fmt.Errorf("valid provider_event_id and amount_cents are required")
	}
	requestHash := hashRequest(eventType, account, transaction, amount)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `SELECT ct.id::text,ct.card_id::text,ct.account_id::text,ct.merchant,ct.authorized_amount,ct.settled_amount,COALESCE(ct.settlement_journal_transaction_id::text,''),COALESCE(ct.reversal_journal_transaction_id::text,''),ct.currency,ct.status
		FROM card_transactions ct JOIN accounts a ON a.id=ct.account_id
		JOIN business_members bm ON bm.business_id=a.business_id
		WHERE ct.id=$1::uuid AND ct.account_id=$2::uuid AND bm.user_id=$3::uuid AND bm.role='owner'
		FOR UPDATE OF a,ct`, transaction, account, user).Scan(&out.ID, &out.CardID, &out.AccountID, &out.Merchant, &out.AuthorizedAmount, &out.SettledAmount, &out.SettlementJournal, &out.ReversalJournal, &out.Currency, &out.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if replay, found, err := eventReplay(ctx, tx, eventID, eventType, requestHash); err != nil || found {
		if err != nil {
			return out, err
		}
		if err := tx.Commit(ctx); err != nil {
			return out, err
		}
		return replay, nil
	}
	if eventType == "settlement" {
		if out.Status != "authorized" || amount > out.AuthorizedAmount {
			return out, ErrInvalidState
		}
		if _, err := tx.Exec(ctx, `UPDATE account_holds SET status='released',released_at=NOW() WHERE card_transaction_id=$1::uuid AND status='active'`, transaction); err != nil {
			return out, err
		}
		journalID, err := postJournal(ctx, tx, account, amount, "card_settlement", "Card purchase at "+out.Merchant, false)
		if err != nil {
			return out, err
		}
		_, err = tx.Exec(ctx, `UPDATE card_transactions SET status='settled',settled_amount=$2,settlement_journal_transaction_id=$3::uuid,updated_at=NOW() WHERE id=$1::uuid`, transaction, amount, journalID)
		if err != nil {
			return out, err
		}
		out.Status, out.SettledAmount = "settled", amount
		out.SettlementJournal = journalID
	} else {
		if out.Status != "settled" {
			return out, ErrInvalidState
		}
		journalID, err := postJournal(ctx, tx, account, out.SettledAmount, "card_reversal", "Reversal for card purchase at "+out.Merchant, true)
		if err != nil {
			return out, err
		}
		_, err = tx.Exec(ctx, `UPDATE card_transactions SET status='reversed',reversal_journal_transaction_id=$2::uuid,updated_at=NOW() WHERE id=$1::uuid`, transaction, journalID)
		if err != nil {
			return out, err
		}
		out.Status = "reversed"
		out.ReversalJournal = journalID
	}
	if _, err := tx.Exec(ctx, `INSERT INTO card_events(card_transaction_id,provider_event_id,event_type,request_hash) VALUES($1::uuid,$2,$3,$4)`, transaction, eventID, eventType, requestHash); err != nil {
		return out, err
	}
	if err := tx.Commit(ctx); err != nil {
		return out, err
	}
	return out, nil
}

func eventReplay(ctx context.Context, tx pgx.Tx, eventID, eventType, requestHash string) (CardTransaction, bool, error) {
	var out CardTransaction
	var oldType, oldHash string
	err := tx.QueryRow(ctx, `SELECT ct.id::text,ct.card_id::text,ct.account_id::text,ct.merchant,ct.authorized_amount,ct.settled_amount,COALESCE(ct.settlement_journal_transaction_id::text,''),COALESCE(ct.reversal_journal_transaction_id::text,''),ct.currency,ct.status,ce.event_type,ce.request_hash
		FROM card_events ce JOIN card_transactions ct ON ct.id=ce.card_transaction_id WHERE ce.provider_event_id=$1`, eventID).
		Scan(&out.ID, &out.CardID, &out.AccountID, &out.Merchant, &out.AuthorizedAmount, &out.SettledAmount, &out.SettlementJournal, &out.ReversalJournal, &out.Currency, &out.Status, &oldType, &oldHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	if oldType != eventType || oldHash != requestHash {
		return out, false, ErrEventConflict
	}
	out.Duplicate = true
	if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0)::bigint FROM account_holds WHERE card_transaction_id=$1::uuid AND status='active'`, out.ID).Scan(&out.ActiveHold); err != nil {
		return out, false, err
	}
	return out, true, nil
}

func postJournal(ctx context.Context, tx pgx.Tx, account string, amount int64, kind, description string, reversal bool) (string, error) {
	var liability, cash, journalID string
	if err := tx.QueryRow(ctx, `SELECT id::text FROM ledger_accounts WHERE account_id=$1::uuid AND account_type='liability'`, account).Scan(&liability); err != nil {
		return "", err
	}
	if err := tx.QueryRow(ctx, `SELECT id::text FROM ledger_accounts WHERE code='SYS_BANK_CASH_USD'`).Scan(&cash); err != nil {
		return "", err
	}
	if amount <= 0 {
		return "", fmt.Errorf("journal amount must be positive")
	}
	ref, err := randomReference("CARD")
	if err != nil {
		return "", err
	}
	if err := tx.QueryRow(ctx, `INSERT INTO journal_transactions(reference,transaction_type,description,status) VALUES($1,$2,$3,'draft') RETURNING id::text`, ref, kind, description).Scan(&journalID); err != nil {
		return "", err
	}
	debit, credit := liability, cash
	if reversal {
		debit, credit = cash, liability
	}
	if _, err := tx.Exec(ctx, `INSERT INTO journal_entries(journal_transaction_id,ledger_account_id,direction,amount,currency)
		VALUES($1::uuid,$2::uuid,'debit',$3,'USD'),($1::uuid,$4::uuid,'credit',$3,'USD')`, journalID, debit, amount, credit); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE journal_transactions SET status='posted' WHERE id=$1::uuid`, journalID); err != nil {
		return "", err
	}
	return journalID, nil
}

func newLast4() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(10000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%04d", n.Int64()), nil
}

func randomReference(prefix string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + "-" + strings.ToUpper(hex.EncodeToString(b[:])), nil
}

func hashRequest(kind string, fields ...any) string {
	data, _ := json.Marshal(append([]any{kind}, fields...))
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
