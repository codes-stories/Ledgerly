package ledger

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrAccountNotFound = errors.New("account not found")
var ErrIdempotencyConflict = errors.New("idempotency key conflict")

type Service struct{ db *pgxpool.Pool }

func New(db *pgxpool.Pool) *Service { return &Service{db: db} }

type Balance struct {
	AccountID        string `json:"account_id"`
	Currency         string `json:"currency"`
	LedgerBalance    int64  `json:"ledger_balance_cents"`
	ActiveHolds      int64  `json:"active_holds_cents"`
	AvailableBalance int64  `json:"available_balance_cents"`
}
type Account struct {
	ID            string `json:"id"`
	BusinessID    string `json:"business_id"`
	AccountNumber string `json:"account_number"`
	Currency      string `json:"currency"`
	Status        string `json:"status"`
}
type FundResult struct {
	JournalTransactionID string `json:"journal_transaction_id"`
	Reference            string `json:"reference"`
	Amount               int64  `json:"amount_cents"`
	Currency             string `json:"currency"`
	Status               string `json:"status"`
	Duplicate            bool   `json:"duplicate"`
}

type Transaction struct {
	ID          string    `json:"id"`
	Reference   string    `json:"reference"`
	Type        string    `json:"transaction_type"`
	Description string    `json:"description"`
	Amount      int64     `json:"amount_cents"`
	Direction   string    `json:"direction"`
	Currency    string    `json:"currency"`
	CreatedAt   time.Time `json:"created_at"`
}

func (s *Service) List(ctx context.Context, user string) ([]Account, error) {
	rows, e := s.db.Query(ctx, `SELECT a.id::text,a.business_id::text,a.account_number,a.currency,a.status FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id WHERE bm.user_id=$1::uuid AND bm.role='owner' ORDER BY a.created_at`, user)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		var a Account
		if e := rows.Scan(&a.ID, &a.BusinessID, &a.AccountNumber, &a.Currency, &a.Status); e != nil {
			return nil, e
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func (s *Service) Balance(ctx context.Context, user, account string) (Balance, error) {
	var b Balance
	e := s.db.QueryRow(ctx, `
 SELECT a.id::text,a.currency,
		 COALESCE(SUM(CASE WHEN je.direction=la.normal_balance THEN je.amount ELSE -je.amount END),0)::bigint,
		 COALESCE((SELECT SUM(h.amount) FROM account_holds h WHERE h.account_id=a.id AND h.status='active'),0)::bigint
 FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id
 JOIN ledger_accounts la ON la.account_id=a.id
 LEFT JOIN journal_entries je ON je.ledger_account_id=la.id AND EXISTS(
  SELECT 1 FROM journal_transactions jt WHERE jt.id=je.journal_transaction_id AND jt.status='posted')
 WHERE a.id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner'
	 GROUP BY a.id,a.currency`, account, user).Scan(&b.AccountID, &b.Currency, &b.LedgerBalance, &b.ActiveHolds)
	if errors.Is(e, pgx.ErrNoRows) {
		return b, ErrAccountNotFound
	}
	if e != nil {
		return b, e
	}
	b.AvailableBalance = b.LedgerBalance - b.ActiveHolds
	return b, nil
}

func (s *Service) Transactions(ctx context.Context, user, account string) ([]Transaction, error) {
	rows, e := s.db.Query(ctx, `
		SELECT jt.id::text,jt.reference,jt.transaction_type,jt.description,
		       COALESCE(SUM(je.amount),0)::bigint,
		       CASE WHEN COALESCE(SUM(je.amount) FILTER (WHERE je.direction=la.normal_balance),0) >=
		                      COALESCE(SUM(je.amount) FILTER (WHERE je.direction<>la.normal_balance),0)
		            THEN 'credit' ELSE 'debit' END,
		       a.currency,jt.created_at
		FROM accounts a
		JOIN business_members bm ON bm.business_id=a.business_id AND bm.user_id=$2::uuid AND bm.role='owner'
		JOIN ledger_accounts la ON la.account_id=a.id
		JOIN journal_entries je ON je.ledger_account_id=la.id
		JOIN journal_transactions jt ON jt.id=je.journal_transaction_id AND jt.status='posted'
		WHERE a.id=$1::uuid
		GROUP BY jt.id,jt.reference,jt.transaction_type,jt.description,la.normal_balance,a.currency
		ORDER BY jt.created_at DESC LIMIT 100`, account, user)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Transaction{}
	for rows.Next() {
		var item Transaction
		if e := rows.Scan(&item.ID, &item.Reference, &item.Type, &item.Description, &item.Amount, &item.Direction, &item.Currency, &item.CreatedAt); e != nil {
			return nil, e
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Transaction returns one posted journal summary only when the requester owns its account.
func (s *Service) Transaction(ctx context.Context, user, account, transaction string) (Transaction, error) {
	var item Transaction
	err := s.db.QueryRow(ctx, `
		SELECT jt.id::text,jt.reference,jt.transaction_type,jt.description,
		       COALESCE(SUM(je.amount),0)::bigint,
	       CASE WHEN COALESCE(SUM(je.amount) FILTER (WHERE je.direction=la.normal_balance),0) >=
	                      COALESCE(SUM(je.amount) FILTER (WHERE je.direction<>la.normal_balance),0)
	            THEN 'credit' ELSE 'debit' END,
	       a.currency,jt.created_at
		FROM accounts a
		JOIN business_members bm ON bm.business_id=a.business_id AND bm.user_id=$2::uuid AND bm.role='owner'
		JOIN ledger_accounts la ON la.account_id=a.id
		JOIN journal_entries je ON je.ledger_account_id=la.id
		JOIN journal_transactions jt ON jt.id=je.journal_transaction_id AND jt.status='posted'
		WHERE a.id=$1::uuid AND jt.id=$3::uuid
		GROUP BY jt.id,jt.reference,jt.transaction_type,jt.description,la.normal_balance,a.currency`, account, user, transaction).
		Scan(&item.ID, &item.Reference, &item.Type, &item.Description, &item.Amount, &item.Direction, &item.Currency, &item.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transaction{}, ErrAccountNotFound
	}
	return item, err
}

func (s *Service) Fund(ctx context.Context, user, account, key string, amount int64) (FundResult, error) {
	if amount <= 0 {
		return FundResult{}, fmt.Errorf("amount_cents must be positive")
	}
	if len(key) < 8 || len(key) > 128 {
		return FundResult{}, fmt.Errorf("Idempotency-Key must be 8-128 characters")
	}
	raw, _ := json.Marshal(struct {
		Account  string `json:"account"`
		Amount   int64  `json:"amount"`
		Currency string `json:"currency"`
	}{account, amount, "USD"})
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	scope := "fund:" + user + ":" + account
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return FundResult{}, e
	}
	defer tx.Rollback(ctx)
	var idem string
	e = tx.QueryRow(ctx, `INSERT INTO idempotency_keys(scope,idempotency_key,request_hash) VALUES($1,$2,$3) ON CONFLICT(scope,idempotency_key) DO NOTHING RETURNING id::text`, scope, key, hash).Scan(&idem)
	if errors.Is(e, pgx.ErrNoRows) {
		var oldHash string
		var oldID *string
		e = tx.QueryRow(ctx, `SELECT request_hash,journal_transaction_id::text FROM idempotency_keys WHERE scope=$1 AND idempotency_key=$2 FOR UPDATE`, scope, key).Scan(&oldHash, &oldID)
		if e != nil {
			return FundResult{}, e
		}
		if oldHash != hash {
			return FundResult{}, ErrIdempotencyConflict
		}
		if oldID == nil {
			return FundResult{}, fmt.Errorf("request still processing; retry")
		}
		var out FundResult
		e = tx.QueryRow(ctx, `
			SELECT jt.id::text,jt.reference,COALESCE(SUM(je.amount) FILTER (WHERE je.direction='debit'),0)::bigint,
			       min(je.currency),jt.status
			FROM journal_transactions jt JOIN journal_entries je ON je.journal_transaction_id=jt.id
			WHERE jt.id=$1::uuid GROUP BY jt.id,jt.reference,jt.status`, *oldID).Scan(&out.JournalTransactionID, &out.Reference, &out.Amount, &out.Currency, &out.Status)
		if e != nil {
			return out, e
		}
		out.Duplicate = true
		if e = tx.Commit(ctx); e != nil {
			return out, e
		}
		return out, nil
	}
	if e != nil {
		return FundResult{}, e
	}
	var liability, cash string
	e = tx.QueryRow(ctx, `SELECT la.id::text FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id JOIN ledger_accounts la ON la.account_id=a.id WHERE a.id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner' AND a.status='active' FOR UPDATE OF a`, account, user).Scan(&liability)
	if errors.Is(e, pgx.ErrNoRows) {
		return FundResult{}, ErrAccountNotFound
	}
	if e != nil {
		return FundResult{}, e
	}
	e = tx.QueryRow(ctx, `SELECT id::text FROM ledger_accounts WHERE code='SYS_BANK_CASH_USD'`).Scan(&cash)
	if e != nil {
		return FundResult{}, e
	}
	var jid, ref string
	e = tx.QueryRow(ctx, `INSERT INTO journal_transactions(reference,transaction_type,description,status) VALUES('FUND-'||upper(replace(gen_random_uuid()::text,'-','')),'account_funding','Simulated demo funding','draft') RETURNING id::text,reference`).Scan(&jid, &ref)
	if e != nil {
		return FundResult{}, e
	}
	_, e = tx.Exec(ctx, `INSERT INTO journal_entries(journal_transaction_id,ledger_account_id,direction,amount,currency) VALUES($1::uuid,$2::uuid,'debit',$3,'USD'),($1::uuid,$4::uuid,'credit',$3,'USD')`, jid, cash, amount, liability)
	if e != nil {
		return FundResult{}, e
	}
	var debits, credits int64
	e = tx.QueryRow(ctx, `SELECT COALESCE(SUM(amount) FILTER(WHERE direction='debit'),0)::bigint,COALESCE(SUM(amount) FILTER(WHERE direction='credit'),0)::bigint FROM journal_entries WHERE journal_transaction_id=$1::uuid`, jid).Scan(&debits, &credits)
	if e != nil {
		return FundResult{}, e
	}
	if debits != credits || debits != amount {
		return FundResult{}, fmt.Errorf("unbalanced journal: debit=%d credit=%d", debits, credits)
	}
	_, e = tx.Exec(ctx, `UPDATE journal_transactions SET status='posted' WHERE id=$1::uuid`, jid)
	if e != nil {
		return FundResult{}, e
	}
	_, e = tx.Exec(ctx, `UPDATE idempotency_keys SET journal_transaction_id=$2::uuid WHERE id=$1::uuid`, idem, jid)
	if e != nil {
		return FundResult{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return FundResult{}, e
	}
	return FundResult{JournalTransactionID: jid, Reference: ref, Amount: amount, Currency: "USD", Status: "posted"}, nil
}
