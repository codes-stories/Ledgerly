package payment

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound              = errors.New("payment or account not found")
	ErrInsufficient          = errors.New("insufficient available funds")
	ErrConflict              = errors.New("payment request conflict")
	ErrInvalidState          = errors.New("invalid payment state")
	ErrEventConflict         = errors.New("provider event id conflict")
	ErrBeneficiaryUnverified = errors.New("beneficiary is not eligible for payment")
	ErrConfirmationExpired   = errors.New("payment confirmation is expired or unavailable")
)

// Provider is deliberately implemented only by the local simulator in this phase.
type Provider interface {
	InitiateTransfer(context.Context, string, int64) (string, error)
}

type SimulatedProvider struct{}

func (SimulatedProvider) InitiateTransfer(_ context.Context, reference string, _ int64) (string, error) {
	return "SIM-" + reference, nil
}

type Service struct {
	db       *pgxpool.Pool
	provider Provider
}

func New(db *pgxpool.Pool, provider Provider) *Service { return &Service{db: db, provider: provider} }

type Payment struct {
	ID                 string     `json:"id"`
	AccountID          string     `json:"account_id"`
	Reference          string     `json:"reference"`
	ProviderReference  string     `json:"provider_reference"`
	RecipientName      string     `json:"recipient_name"`
	RecipientAccount   string     `json:"recipient_account_mask"`
	Amount             int64      `json:"amount_cents"`
	FeeAmount          int64      `json:"fee_cents"`
	Currency           string     `json:"currency"`
	Status             string     `json:"status"`
	Purpose            string     `json:"purpose"`
	InvoiceReference   string     `json:"invoice_reference,omitempty"`
	FailureReason      string     `json:"failure_reason,omitempty"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	JournalTransaction string     `json:"journal_transaction_id,omitempty"`
	ReturnJournal      string     `json:"return_journal_transaction_id,omitempty"`
	ActiveHold         int64      `json:"active_hold_cents"`
	SettledAmount      int64      `json:"settled_cents"`
	ReturnedAmount     int64      `json:"returned_cents"`
	SettlementStatus   string     `json:"settlement_status"`
	Duplicate          bool       `json:"duplicate,omitempty"`
}

type Preview struct {
	ConfirmationID     string    `json:"confirmation_id"`
	BeneficiaryID      string    `json:"beneficiary_id"`
	RecipientName      string    `json:"recipient_name"`
	BusinessName       string    `json:"recipient_business_name,omitempty"`
	RecipientMask      string    `json:"recipient_account_mask"`
	BankName           string    `json:"bank_name,omitempty"`
	VerificationStatus string    `json:"verification_status"`
	Notice             string    `json:"verification_notice"`
	Amount             int64     `json:"amount_cents"`
	Fee                int64     `json:"fee_cents"`
	Tax                int64     `json:"tax_cents"`
	Total              int64     `json:"total_debit_cents"`
	Currency           string    `json:"currency"`
	Purpose            string    `json:"purpose"`
	InvoiceReference   string    `json:"invoice_reference,omitempty"`
	ExpectedStatus     string    `json:"expected_status"`
	ExpiresAt          time.Time `json:"expires_at"`
}

func (s *Service) Create(ctx context.Context, user, account, key, recipientName, recipientMask string, amount int64) (Payment, error) {
	var out Payment
	recipientName, recipientMask = strings.TrimSpace(recipientName), strings.TrimSpace(recipientMask)
	if amount <= 0 || amount > 100_000_000 || len(key) < 8 || len(key) > 128 || recipientName == "" || len(recipientName) > 120 || recipientMask == "" || len(recipientMask) > 32 {
		return out, fmt.Errorf("valid Idempotency-Key, recipient details, and positive amount_cents are required")
	}
	requestHash := requestHash("create", account, recipientName, recipientMask, amount)
	scope := "payment:" + user + ":" + account
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	var idemID string
	err = tx.QueryRow(ctx, `INSERT INTO idempotency_keys(scope,idempotency_key,request_hash) VALUES($1,$2,$3)
		ON CONFLICT(scope,idempotency_key) DO NOTHING RETURNING id::text`, scope, key, requestHash).Scan(&idemID)
	if errors.Is(err, pgx.ErrNoRows) {
		var oldHash string
		var paymentID *string
		if err := tx.QueryRow(ctx, `SELECT request_hash,payment_id::text FROM idempotency_keys WHERE scope=$1 AND idempotency_key=$2 FOR UPDATE`, scope, key).Scan(&oldHash, &paymentID); err != nil {
			return out, err
		}
		if oldHash != requestHash {
			return out, ErrConflict
		}
		if paymentID == nil {
			return out, fmt.Errorf("request still processing; retry")
		}
		out, err = scanPayment(ctx, tx, *paymentID)
		if err != nil {
			return out, err
		}
		out.Duplicate = true
		if err := tx.Commit(ctx); err != nil {
			return out, err
		}
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var ledgerAccountID string
	err = tx.QueryRow(ctx, `SELECT a.id::text FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id
		WHERE a.id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner' AND a.status='active' FOR UPDATE OF a`, account, user).Scan(&ledgerAccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	var balance, holds int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(CASE WHEN je.direction=la.normal_balance THEN je.amount ELSE -je.amount END),0)::bigint
		FROM ledger_accounts la LEFT JOIN journal_entries je ON je.ledger_account_id=la.id
		LEFT JOIN journal_transactions jt ON jt.id=je.journal_transaction_id AND jt.status='posted'
		WHERE la.account_id=$1::uuid AND la.account_type='liability' AND (je.id IS NULL OR jt.id IS NOT NULL)`, account).Scan(&balance); err != nil {
		return out, err
	}
	if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0)::bigint FROM account_holds WHERE account_id=$1::uuid AND status='active'`, account).Scan(&holds); err != nil {
		return out, err
	}
	if balance-holds < amount {
		return out, ErrInsufficient
	}
	reference, err := newReference("PAY")
	if err != nil {
		return out, err
	}
	providerReference, err := s.provider.InitiateTransfer(ctx, reference, amount)
	if err != nil {
		return out, fmt.Errorf("payment provider initiation failed: %w", err)
	}
	err = tx.QueryRow(ctx, `INSERT INTO payments(account_id,initiated_by,reference,provider_reference,recipient_name,recipient_account_mask,amount,status)
		VALUES($1::uuid,$2::uuid,$3,$4,$5,$6,$7,'pending') RETURNING id::text,account_id::text,reference,provider_reference,recipient_name,recipient_account_mask,amount,currency,status`,
		account, user, reference, providerReference, recipientName, recipientMask, amount).
		Scan(&out.ID, &out.AccountID, &out.Reference, &out.ProviderReference, &out.RecipientName, &out.RecipientAccount, &out.Amount, &out.Currency, &out.Status)
	if err != nil {
		return out, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO account_holds(account_id,payment_id,amount,currency,status) VALUES($1::uuid,$2::uuid,$3,'USD','active')`, account, out.ID, amount); err != nil {
		return out, err
	}
	if _, err := tx.Exec(ctx, `UPDATE idempotency_keys SET payment_id=$2::uuid WHERE id=$1::uuid`, idemID, out.ID); err != nil {
		return out, err
	}
	out.ActiveHold = amount
	if err := tx.Commit(ctx); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Service) PreviewPayment(ctx context.Context, user, account, beneficiaryID, purpose, invoiceReference string, amount int64) (Preview, error) {
	var out Preview
	purpose = strings.TrimSpace(purpose)
	invoiceReference = strings.TrimSpace(invoiceReference)
	if amount <= 0 || amount > 100_000_000 || purpose == "" || len(purpose) > 240 || len(invoiceReference) > 80 {
		return out, fmt.Errorf("valid amount_cents, purpose, and optional invoice reference are required")
	}
	var name, mask, verification, beneficiaryType, bankName, businessName, fingerprint string
	err := s.db.QueryRow(ctx, `SELECT b.display_name,b.destination_mask,b.verification_status,b.beneficiary_type,COALESCE(b.bank_name,''),COALESCE(biz.display_name,''),b.destination_fingerprint
		FROM beneficiaries b JOIN accounts payer ON payer.id=b.payer_account_id
		JOIN business_members bm ON bm.business_id=payer.business_id AND bm.user_id=$3::uuid AND bm.role='owner'
		LEFT JOIN business_members rbm ON rbm.user_id=b.ledgerly_user_id AND rbm.role='owner'
		LEFT JOIN businesses biz ON biz.id=rbm.business_id
		WHERE b.id=$1::uuid AND b.payer_account_id=$2::uuid`, beneficiaryID, account, user).
		Scan(&name, &mask, &verification, &beneficiaryType, &bankName, &businessName, &fingerprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if verification != "ledgerly_account_verified" && verification != "customer_attested" {
		return out, ErrBeneficiaryUnverified
	}
	var balance, holds int64
	err = s.db.QueryRow(ctx, `SELECT COALESCE(SUM(CASE WHEN je.direction=la.normal_balance THEN je.amount ELSE -je.amount END),0)::bigint,
		COALESCE((SELECT SUM(amount) FROM account_holds WHERE account_id=$1::uuid AND status='active'),0)::bigint
		FROM ledger_accounts la LEFT JOIN journal_entries je ON je.ledger_account_id=la.id
		LEFT JOIN journal_transactions jt ON jt.id=je.journal_transaction_id AND jt.status='posted'
		WHERE la.account_id=$1::uuid AND la.account_type='liability' AND (je.id IS NULL OR jt.id IS NOT NULL)`, account).Scan(&balance, &holds)
	if err != nil {
		return out, err
	}
	if balance-holds < amount {
		return out, ErrInsufficient
	}
	// No tax rule or fee is applied unless an enabled, applicable rule is configured.
	const fee int64 = 0
	const tax int64 = 0
	requestHash := requestHash("payment_preview", account, beneficiaryID, fingerprint, amount, purpose, invoiceReference, fee, tax)
	err = s.db.QueryRow(ctx, `INSERT INTO payment_confirmations(account_id,initiated_by,beneficiary_id,request_hash,amount,purpose,invoice_reference,fee_amount,total_debit,expires_at)
		VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,NULLIF($7,''),$8,$9,NOW()+INTERVAL '10 minutes')
		RETURNING id::text,expires_at`, account, user, beneficiaryID, requestHash, amount, purpose, invoiceReference, fee, amount+fee).Scan(&out.ConfirmationID, &out.ExpiresAt)
	if err != nil {
		return out, err
	}
	out.BeneficiaryID, out.RecipientName, out.BusinessName = beneficiaryID, name, businessName
	out.RecipientMask, out.BankName, out.VerificationStatus = mask, bankName, verification
	out.Notice = "Ledgerly internal account matched; no external bank destination is verified."
	if beneficiaryType == "external" {
		out.Notice = "External beneficiary is customer-attested and not independently verified by Ledgerly. Transfer is simulated."
	}
	out.Amount, out.Fee, out.Tax, out.Total, out.Currency = amount, fee, tax, amount+fee, "USD"
	out.Purpose, out.InvoiceReference, out.ExpectedStatus = purpose, invoiceReference, "pending"
	return out, nil
}

// Confirm accepts only a stored, unexpired preview. The idempotency key is derived
// from the confirmation UUID so concurrent retries cannot create two payments.
func (s *Service) ConfirmPayment(ctx context.Context, user, account, confirmationID string) (Payment, error) {
	var out Payment
	err := s.db.QueryRow(ctx, `SELECT p.id::text,p.account_id::text,p.reference,p.provider_reference,p.recipient_name,p.recipient_account_mask,p.amount,p.fee_amount,p.currency,p.status,p.purpose,COALESCE(p.invoice_reference,''),COALESCE(p.failure_reason,''),p.completed_at,p.created_at,COALESCE(p.journal_transaction_id::text,''),COALESCE(p.return_journal_transaction_id::text,''),p.settled_amount,p.returned_amount,p.settlement_status,COALESCE((SELECT SUM(h.amount) FROM account_holds h WHERE h.payment_id=p.id AND h.status='active'),0)::bigint
		FROM payments p JOIN accounts a ON a.id=p.account_id JOIN business_members bm ON bm.business_id=a.business_id
		WHERE p.payment_confirmation_id=$1::uuid AND p.account_id=$2::uuid AND bm.user_id=$3::uuid AND bm.role='owner'`, confirmationID, account, user).
		Scan(&out.ID, &out.AccountID, &out.Reference, &out.ProviderReference, &out.RecipientName, &out.RecipientAccount, &out.Amount, &out.FeeAmount, &out.Currency, &out.Status, &out.Purpose, &out.InvoiceReference, &out.FailureReason, &out.CompletedAt, &out.CreatedAt, &out.JournalTransaction, &out.ReturnJournal, &out.SettledAmount, &out.ReturnedAmount, &out.SettlementStatus, &out.ActiveHold)
	if err == nil {
		out.Duplicate = true
		return out, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	var beneficiaryID, purpose, invoiceReference, mask, name, verification string
	var amount int64
	var status string
	err = s.db.QueryRow(ctx, `SELECT pc.beneficiary_id::text,pc.purpose,COALESCE(pc.invoice_reference,''),pc.amount,pc.status,b.destination_mask,b.display_name,b.verification_status
		FROM payment_confirmations pc JOIN beneficiaries b ON b.id=pc.beneficiary_id
		JOIN accounts a ON a.id=pc.account_id JOIN business_members bm ON bm.business_id=a.business_id
		WHERE pc.id=$1::uuid AND pc.account_id=$2::uuid AND pc.initiated_by=$3::uuid AND bm.user_id=$3::uuid AND bm.role='owner' AND pc.expires_at>NOW()
		AND b.verification_status IN ('ledgerly_account_verified','customer_attested')`, confirmationID, account, user).
		Scan(&beneficiaryID, &purpose, &invoiceReference, &amount, &status, &mask, &name, &verification)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrConfirmationExpired
	}
	if err != nil {
		return out, err
	}
	if status != "awaiting_confirmation" && status != "confirmed" {
		return out, ErrInvalidState
	}
	command, err := s.db.Exec(ctx, `UPDATE payment_confirmations SET status='confirmed',confirmed_at=COALESCE(confirmed_at,NOW())
		WHERE id=$1::uuid AND status IN ('awaiting_confirmation','confirmed') AND expires_at>NOW()`, confirmationID)
	if err != nil {
		return out, err
	}
	if command.RowsAffected() == 0 {
		return out, ErrConfirmationExpired
	}
	created, err := s.Create(ctx, user, account, "confirmed-payment:"+confirmationID, name, mask, amount)
	if err != nil {
		_, _ = s.db.Exec(ctx, `UPDATE payment_confirmations SET status='awaiting_confirmation',confirmed_at=NULL WHERE id=$1::uuid AND status='confirmed' AND NOT EXISTS(SELECT 1 FROM payments WHERE payment_confirmation_id=$1::uuid)`, confirmationID)
		return out, err
	}
	// Stamp the receiver linkage for internal Ledgerly beneficiaries so the
	// completion journal credits the receiver and received payments are queryable.
	var receiverUser, receiverAccount *string
	if err := s.db.QueryRow(ctx, `SELECT b.ledgerly_user_id::text,
		(SELECT a.id::text FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id
		 WHERE bm.user_id=b.ledgerly_user_id AND bm.role='owner' AND a.status='active' ORDER BY a.created_at LIMIT 1)
		FROM beneficiaries b WHERE b.id=$1::uuid AND b.beneficiary_type='ledgerly' AND b.ledgerly_user_id IS NOT NULL`, beneficiaryID).
		Scan(&receiverUser, &receiverAccount); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	if _, err := s.db.Exec(ctx, `UPDATE payments SET payment_confirmation_id=$2::uuid,purpose=$3,invoice_reference=NULLIF($4,''),fee_amount=0,
		receiver_user_id=$5::uuid,receiver_account_id=$6::uuid
		WHERE id=$1::uuid AND (payment_confirmation_id IS NULL OR payment_confirmation_id=$2::uuid)`,
		created.ID, confirmationID, purpose, invoiceReference, receiverUser, receiverAccount); err != nil {
		return out, err
	}
	return s.GetOwnedPayment(ctx, user, account, created.ID, created.Duplicate)
}

func (s *Service) CancelConfirmation(ctx context.Context, user, account, confirmationID string) error {
	command, err := s.db.Exec(ctx, `UPDATE payment_confirmations SET status='cancelled' WHERE id=$1::uuid AND account_id=$2::uuid AND initiated_by=$3::uuid AND status='awaiting_confirmation'`, confirmationID, account, user)
	if err != nil {
		return err
	}
	if command.RowsAffected() == 0 {
		return ErrConfirmationExpired
	}
	return nil
}

func (s *Service) GetOwnedPayment(ctx context.Context, user, account, paymentID string, duplicate bool) (Payment, error) {
	var out Payment
	err := s.db.QueryRow(ctx, `SELECT p.id::text,p.account_id::text,p.reference,p.provider_reference,p.recipient_name,p.recipient_account_mask,p.amount,p.fee_amount,p.currency,p.status,p.purpose,COALESCE(p.invoice_reference,''),COALESCE(p.failure_reason,''),p.completed_at,p.created_at,COALESCE(p.journal_transaction_id::text,''),COALESCE(p.return_journal_transaction_id::text,''),p.settled_amount,p.returned_amount,p.settlement_status,COALESCE((SELECT SUM(h.amount) FROM account_holds h WHERE h.payment_id=p.id AND h.status='active'),0)::bigint
		FROM payments p JOIN accounts a ON a.id=p.account_id JOIN business_members bm ON bm.business_id=a.business_id
		WHERE p.id=$1::uuid AND p.account_id=$2::uuid AND bm.user_id=$3::uuid AND bm.role='owner'`, paymentID, account, user).
		Scan(&out.ID, &out.AccountID, &out.Reference, &out.ProviderReference, &out.RecipientName, &out.RecipientAccount, &out.Amount, &out.FeeAmount, &out.Currency, &out.Status, &out.Purpose, &out.InvoiceReference, &out.FailureReason, &out.CompletedAt, &out.CreatedAt, &out.JournalTransaction, &out.ReturnJournal, &out.SettledAmount, &out.ReturnedAmount, &out.SettlementStatus, &out.ActiveHold)
	out.Duplicate = duplicate
	return out, err
}

func (s *Service) Complete(ctx context.Context, user, account, paymentID, eventID string) (Payment, error) {
	return s.changeStatus(ctx, user, account, paymentID, eventID, "completed")
}

// Fail releases the pending reservation when the simulated provider rejects the transfer.
func (s *Service) Fail(ctx context.Context, user, account, paymentID, eventID string) (Payment, error) {
	return s.changeStatus(ctx, user, account, paymentID, eventID, "failed")
}

func (s *Service) Return(ctx context.Context, user, account, paymentID, eventID string) (Payment, error) {
	return s.changeStatus(ctx, user, account, paymentID, eventID, "returned")
}

func (s *Service) changeStatus(ctx context.Context, user, account, paymentID, eventID, status string) (Payment, error) {
	var out Payment
	if len(eventID) < 8 || len(eventID) > 200 {
		return out, fmt.Errorf("provider_event_id must be 8-200 characters")
	}
	hash := requestHash(status, account, paymentID)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `SELECT p.id::text,p.account_id::text,p.reference,p.provider_reference,p.recipient_name,p.recipient_account_mask,p.amount,p.currency,p.status,
		COALESCE(p.journal_transaction_id::text,''),COALESCE(p.return_journal_transaction_id::text,'')
		FROM payments p JOIN accounts a ON a.id=p.account_id JOIN business_members bm ON bm.business_id=a.business_id
		WHERE p.id=$1::uuid AND p.account_id=$2::uuid AND bm.user_id=$3::uuid AND bm.role='owner' FOR UPDATE OF a,p`, paymentID, account, user).
		Scan(&out.ID, &out.AccountID, &out.Reference, &out.ProviderReference, &out.RecipientName, &out.RecipientAccount, &out.Amount, &out.Currency, &out.Status, &out.JournalTransaction, &out.ReturnJournal)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if replay, found, err := eventReplay(ctx, tx, eventID, status, hash); err != nil || found {
		if err != nil {
			return out, err
		}
		if err := tx.Commit(ctx); err != nil {
			return out, err
		}
		return replay, nil
	}
	if (status == "completed" && out.Status != "pending") || (status == "failed" && out.Status != "pending") || (status == "returned" && out.Status != "completed") {
		return out, ErrInvalidState
	}
	if status == "returned" {
		// A payment with recorded settlement or return history cannot be wholly
		// reversed by the provider; the original record must stay consistent.
		var processed int64
		if err := tx.QueryRow(ctx, `SELECT settled_amount+returned_amount FROM payments WHERE id=$1::uuid`, paymentID).Scan(&processed); err != nil {
			return out, err
		}
		if processed > 0 {
			return out, ErrInvalidState
		}
	}
	var journalID string
	if status == "completed" || status == "failed" {
		if _, err := tx.Exec(ctx, `UPDATE account_holds SET status='released',released_at=NOW() WHERE payment_id=$1::uuid AND status='active'`, paymentID); err != nil {
			return out, err
		}
	}
	var receiverAccount *string
	if status == "completed" || status == "returned" {
		if err := tx.QueryRow(ctx, `SELECT receiver_account_id::text FROM payments WHERE id=$1::uuid`, paymentID).Scan(&receiverAccount); err != nil {
			return out, err
		}
	}
	if status == "completed" {
		if receiverAccount != nil {
			journalID, err = postAccountTransferJournal(ctx, tx, account, *receiverAccount, out.Amount, "outbound_payment", "Internal payment to "+out.RecipientName)
		} else {
			journalID, err = postPaymentJournal(ctx, tx, account, out.Amount, "outbound_payment", "Simulated outbound payment to "+out.RecipientName, false)
		}
		if err != nil {
			return out, err
		}
		out.JournalTransaction, out.Status = journalID, "completed"
	} else if status == "returned" {
		if receiverAccount != nil {
			journalID, err = postAccountTransferJournal(ctx, tx, *receiverAccount, account, out.Amount, "payment_return", "Return of payment "+out.Reference)
		} else {
			journalID, err = postPaymentJournal(ctx, tx, account, out.Amount, "payment_return", "Return of simulated payment "+out.Reference, true)
		}
		if err != nil {
			return out, err
		}
		out.ReturnJournal, out.Status = journalID, "returned"
	} else if status == "failed" {
		out.Status = "failed"
	}
	if status == "completed" {
		_, err = tx.Exec(ctx, `UPDATE payments SET status='completed',journal_transaction_id=$2::uuid,completed_at=NOW(),updated_at=NOW() WHERE id=$1::uuid`, paymentID, journalID)
	} else if status == "failed" {
		_, err = tx.Exec(ctx, `UPDATE payments SET status='failed',updated_at=NOW() WHERE id=$1::uuid`, paymentID)
	} else {
		_, err = tx.Exec(ctx, `UPDATE payments SET status='returned',return_journal_transaction_id=$2::uuid,updated_at=NOW() WHERE id=$1::uuid`, paymentID, journalID)
	}
	if err != nil {
		return out, err
	}
	if status == "completed" {
		settlementReference, refErr := newReference("SET")
		if refErr != nil {
			return out, refErr
		}
		if _, err := tx.Exec(ctx, `INSERT INTO settlement_records(payment_id,settlement_amount,fee_amount,tax_amount,settlement_reference,provider_reference,supporting_invoice)
			SELECT id,amount,fee_amount,0,$2,provider_reference,NULLIF(invoice_reference,'') FROM payments WHERE id=$1::uuid
			ON CONFLICT(payment_id) DO NOTHING`, paymentID, settlementReference); err != nil {
			return out, err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO payment_events(payment_id,provider_event_id,event_type,request_hash) VALUES($1::uuid,$2,$3,$4)`, paymentID, eventID, status, hash); err != nil {
		return out, err
	}
	if err := tx.Commit(ctx); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Service) List(ctx context.Context, user, account string) ([]Payment, error) {
	rows, err := s.db.Query(ctx, `SELECT p.id::text,p.account_id::text,p.reference,p.provider_reference,p.recipient_name,p.recipient_account_mask,p.amount,p.fee_amount,p.currency,p.status,p.purpose,COALESCE(p.invoice_reference,''),COALESCE(p.failure_reason,''),p.completed_at,p.created_at,
		COALESCE(p.journal_transaction_id::text,''),COALESCE(p.return_journal_transaction_id::text,''),p.settled_amount,p.returned_amount,p.settlement_status,
		COALESCE((SELECT SUM(h.amount) FROM account_holds h WHERE h.payment_id=p.id AND h.status='active'),0)::bigint
		FROM payments p JOIN accounts a ON a.id=p.account_id JOIN business_members bm ON bm.business_id=a.business_id
		WHERE p.account_id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner' ORDER BY p.created_at DESC LIMIT 100`, account, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Payment{}
	for rows.Next() {
		var item Payment
		if err := rows.Scan(&item.ID, &item.AccountID, &item.Reference, &item.ProviderReference, &item.RecipientName, &item.RecipientAccount, &item.Amount, &item.FeeAmount, &item.Currency, &item.Status, &item.Purpose, &item.InvoiceReference, &item.FailureReason, &item.CompletedAt, &item.CreatedAt, &item.JournalTransaction, &item.ReturnJournal, &item.SettledAmount, &item.ReturnedAmount, &item.SettlementStatus, &item.ActiveHold); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func scanPayment(ctx context.Context, tx pgx.Tx, id string) (Payment, error) {
	var out Payment
	err := tx.QueryRow(ctx, `SELECT p.id::text,p.account_id::text,p.reference,p.provider_reference,p.recipient_name,p.recipient_account_mask,p.amount,p.currency,p.status,
		COALESCE(p.journal_transaction_id::text,''),COALESCE(p.return_journal_transaction_id::text,''),p.settled_amount,p.returned_amount,p.settlement_status,
		COALESCE((SELECT SUM(h.amount) FROM account_holds h WHERE h.payment_id=p.id AND h.status='active'),0)::bigint
		FROM payments p WHERE p.id=$1::uuid`, id).Scan(&out.ID, &out.AccountID, &out.Reference, &out.ProviderReference, &out.RecipientName, &out.RecipientAccount, &out.Amount, &out.Currency, &out.Status, &out.JournalTransaction, &out.ReturnJournal, &out.SettledAmount, &out.ReturnedAmount, &out.SettlementStatus, &out.ActiveHold)
	return out, err
}

func eventReplay(ctx context.Context, tx pgx.Tx, eventID, eventType, hash string) (Payment, bool, error) {
	var out Payment
	var oldType, oldHash string
	err := tx.QueryRow(ctx, `SELECT p.id::text,p.account_id::text,p.reference,p.provider_reference,p.recipient_name,p.recipient_account_mask,p.amount,p.currency,p.status,
		COALESCE(p.journal_transaction_id::text,''),COALESCE(p.return_journal_transaction_id::text,''),p.settled_amount,p.returned_amount,p.settlement_status,pe.event_type,pe.request_hash
		FROM payment_events pe JOIN payments p ON p.id=pe.payment_id WHERE pe.provider_event_id=$1`, eventID).
		Scan(&out.ID, &out.AccountID, &out.Reference, &out.ProviderReference, &out.RecipientName, &out.RecipientAccount, &out.Amount, &out.Currency, &out.Status, &out.JournalTransaction, &out.ReturnJournal, &out.SettledAmount, &out.ReturnedAmount, &out.SettlementStatus, &oldType, &oldHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	if oldType != eventType || oldHash != hash {
		return out, false, ErrEventConflict
	}
	if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0)::bigint FROM account_holds WHERE payment_id=$1::uuid AND status='active'`, out.ID).Scan(&out.ActiveHold); err != nil {
		return out, false, err
	}
	out.Duplicate = true
	return out, true, nil
}

func postPaymentJournal(ctx context.Context, tx pgx.Tx, account string, amount int64, kind, description string, reversal bool) (string, error) {
	var liability, cash, jid string
	if err := tx.QueryRow(ctx, `SELECT id::text FROM ledger_accounts WHERE account_id=$1::uuid AND account_type='liability'`, account).Scan(&liability); err != nil {
		return "", err
	}
	if err := tx.QueryRow(ctx, `SELECT id::text FROM ledger_accounts WHERE code='SYS_BANK_CASH_USD'`).Scan(&cash); err != nil {
		return "", err
	}
	ref, err := newReference("JRN")
	if err != nil {
		return "", err
	}
	if err := tx.QueryRow(ctx, `INSERT INTO journal_transactions(reference,transaction_type,description,status) VALUES($1,$2,$3,'draft') RETURNING id::text`, ref, kind, description).Scan(&jid); err != nil {
		return "", err
	}
	debit, credit := liability, cash
	if reversal {
		debit, credit = cash, liability
	}
	if _, err := tx.Exec(ctx, `INSERT INTO journal_entries(journal_transaction_id,ledger_account_id,direction,amount,currency)
		VALUES($1::uuid,$2::uuid,'debit',$3,'USD'),($1::uuid,$4::uuid,'credit',$3,'USD')`, jid, debit, amount, credit); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE journal_transactions SET status='posted' WHERE id=$1::uuid`, jid); err != nil {
		return "", err
	}
	return jid, nil
}

// postAccountTransferJournal moves funds between two customer liability
// accounts: it debits fromAccount and credits toAccount. Money never leaves
// the platform ledger, so no system cash account is touched.
func postAccountTransferJournal(ctx context.Context, tx pgx.Tx, fromAccount, toAccount string, amount int64, kind, description string) (string, error) {
	if amount <= 0 {
		return "", fmt.Errorf("transfer amount must be positive")
	}
	var fromLedger, toLedger, jid string
	if err := tx.QueryRow(ctx, `SELECT id::text FROM ledger_accounts WHERE account_id=$1::uuid AND account_type='liability'`, fromAccount).Scan(&fromLedger); err != nil {
		return "", err
	}
	if err := tx.QueryRow(ctx, `SELECT id::text FROM ledger_accounts WHERE account_id=$1::uuid AND account_type='liability'`, toAccount).Scan(&toLedger); err != nil {
		return "", err
	}
	ref, err := newReference("JRN")
	if err != nil {
		return "", err
	}
	if err := tx.QueryRow(ctx, `INSERT INTO journal_transactions(reference,transaction_type,description,status) VALUES($1,$2,$3,'draft') RETURNING id::text`, ref, kind, description).Scan(&jid); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO journal_entries(journal_transaction_id,ledger_account_id,direction,amount,currency)
		VALUES($1::uuid,$2::uuid,'debit',$3,'USD'),($1::uuid,$4::uuid,'credit',$3,'USD')`, jid, fromLedger, amount, toLedger); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE journal_transactions SET status='posted' WHERE id=$1::uuid`, jid); err != nil {
		return "", err
	}
	return jid, nil
}

func newReference(prefix string) (string, error) {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	return prefix + "-" + strings.ToUpper(hex.EncodeToString(data[:])), nil
}

func requestHash(kind string, fields ...any) string {
	data, _ := json.Marshal(append([]any{kind}, fields...))
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
