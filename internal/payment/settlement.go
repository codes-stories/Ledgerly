package payment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	taxpkg "github.com/your-github-username/ledgerly/internal/tax"
)

var (
	// ErrNotReceiver is returned when a caller is not the receiver of the payment.
	ErrNotReceiver = errors.New("only the receiver of this payment may settle it")
	// ErrNotEligibleForSettlement covers non-completed or already reversed payments.
	ErrNotEligibleForSettlement = errors.New("payment is not eligible for settlement")
	// ErrSettlementExceedsEligible blocks over-settlement beyond the received amount.
	ErrSettlementExceedsEligible = errors.New("settlement and return exceed the eligible received amount")
)

// SettlementModel documents that a settlement allocates funds the receiver
// already holds; it never debits the receiver a second time.
const SettlementModel = "retained_allocation"

// BreakdownComponent is one tax or fee line shown separately in the settlement UI.
type BreakdownComponent struct {
	Code            string `json:"code"`
	Label           string `json:"label"`
	Kind            string `json:"kind"`
	RateBasisPoints int64  `json:"rate_basis_points"`
	Amount          int64  `json:"amount_cents"`
	Basis           string `json:"basis,omitempty"`
}

// ReceivedPayment is a payment viewed from the receiver side.
type ReceivedPayment struct {
	ID                 string     `json:"id"`
	ReceiverAccountID  string     `json:"receiver_account_id"`
	SenderAccountID    string     `json:"sender_account_id"`
	Reference          string     `json:"reference"`
	SenderName         string     `json:"sender_name"`
	SenderBusiness     string     `json:"sender_business,omitempty"`
	Amount             int64      `json:"original_received_cents"`
	SettledAmount      int64      `json:"settled_cents"`
	ReturnedAmount     int64      `json:"returned_cents"`
	RemainingAmount    int64      `json:"remaining_eligible_cents"`
	Currency           string     `json:"currency"`
	PaymentStatus      string     `json:"payment_status"`
	SettlementStatus   string     `json:"settlement_status"`
	Purpose            string     `json:"purpose"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	JournalTransaction string     `json:"journal_transaction_id,omitempty"`
}

// SettlementRecord is one receiver settlement operation (an allocation).
type SettlementRecord struct {
	ID                  string    `json:"id"`
	PaymentID           string    `json:"payment_id"`
	SettlementReference string    `json:"settlement_reference"`
	SettlementAmount    int64     `json:"settlement_amount_cents"`
	ReturnedAmount      int64     `json:"returned_amount_cents"`
	FeeAmount           int64     `json:"fee_cents"`
	TaxAmount           int64     `json:"tax_cents"`
	Currency            string    `json:"currency"`
	Status              string    `json:"status"`
	ReturnJournal       string    `json:"return_journal_transaction_id,omitempty"`
	CreatedAt           time.Time `json:"created_at"`
}

// ReturnRecord is a compensating return of the unsettled remainder to the sender.
type ReturnRecord struct {
	ID                 string    `json:"id"`
	PaymentID          string    `json:"payment_id"`
	SettlementID       string    `json:"settlement_id,omitempty"`
	Reference          string    `json:"reference"`
	Amount             int64     `json:"amount_cents"`
	Currency           string    `json:"currency"`
	JournalTransaction string    `json:"journal_transaction_id"`
	SenderAccountID    string    `json:"sender_account_id"`
	ReturningAccountID string    `json:"returning_account_id"`
	CreatedAt          time.Time `json:"created_at"`
}

// SettlementDetail is the receiver settlement screen payload.
type SettlementDetail struct {
	Payment           ReceivedPayment      `json:"payment"`
	Settlements       []SettlementRecord   `json:"settlements"`
	Returns           []ReturnRecord       `json:"returns"`
	OriginalReceived  int64                `json:"original_received_cents"`
	TotalSettled      int64                `json:"total_settled_cents"`
	TotalReturned     int64                `json:"total_returned_cents"`
	RemainingEligible int64                `json:"remaining_eligible_cents"`
	UnsettledBalance  int64                `json:"unsettled_balance_cents"`
	FeeComponents     []BreakdownComponent `json:"fee_components"`
	TaxComponents     []BreakdownComponent `json:"tax_components"`
	FeeTotal          int64                `json:"fee_total_cents"`
	TaxTotal          int64                `json:"tax_total_cents"`
	TaxApplicable     bool                 `json:"tax_applicable"`
	TaxReason         string               `json:"tax_reason"`
	FeeReason         string               `json:"fee_reason"`
	SettlementModel   string               `json:"settlement_model"`
	SenderName        string               `json:"sender_name"`
	SenderBusiness    string               `json:"sender_business,omitempty"`
}

// SettlementPreview is the confirmation-dialog payload before a settlement is created.
type SettlementPreview struct {
	PaymentID           string               `json:"payment_id"`
	PaymentReference    string               `json:"payment_reference"`
	SenderName          string               `json:"sender_name"`
	SenderBusiness      string               `json:"sender_business,omitempty"`
	OriginalReceived    int64                `json:"original_received_cents"`
	EligibleRemaining   int64                `json:"eligible_remaining_cents"`
	SettlementAmount    int64                `json:"settlement_amount_cents"`
	ReturnAmount        int64                `json:"return_amount_cents"`
	TotalAccounted      int64                `json:"total_accounted_cents"`
	RemainingAfter      int64                `json:"remaining_after_cents"`
	FeeTotal            int64                `json:"fee_total_cents"`
	TaxTotal            int64                `json:"tax_total_cents"`
	NetSettlementAmount int64                `json:"net_settlement_amount_cents"`
	FeeComponents       []BreakdownComponent `json:"fee_components"`
	TaxComponents       []BreakdownComponent `json:"tax_components"`
	TaxApplicable       bool                 `json:"tax_applicable"`
	TaxReason           string               `json:"tax_reason"`
	FeeReason           string               `json:"fee_reason"`
	Currency            string               `json:"currency"`
	SettlementModel     string               `json:"settlement_model"`
	Note                string               `json:"note"`
}

// SettlementResult is returned after a settlement is recorded.
type SettlementResult struct {
	Settlement SettlementRecord `json:"settlement"`
	Payment    ReceivedPayment  `json:"payment"`
	Duplicate  bool             `json:"duplicate,omitempty"`
}

const receivedPaymentSelect = `SELECT p.id::text,p.receiver_account_id::text,p.account_id::text,p.reference,
	COALESCE(u.full_name,''),COALESCE(b.display_name,''),
	p.amount,p.settled_amount,p.returned_amount,p.currency,p.status,p.settlement_status,
	COALESCE(p.purpose,''),p.completed_at,p.created_at,COALESCE(p.journal_transaction_id::text,'')
	FROM payments p
	JOIN accounts ra ON ra.id=p.receiver_account_id
	JOIN business_members rbm ON rbm.business_id=ra.business_id AND rbm.user_id=$1::uuid AND rbm.role='owner'
	LEFT JOIN users u ON u.id=p.initiated_by
	LEFT JOIN accounts sa ON sa.id=p.account_id
	LEFT JOIN businesses b ON b.id=sa.business_id`

func scanReceivedPayment(row pgx.Row) (ReceivedPayment, error) {
	var out ReceivedPayment
	err := row.Scan(&out.ID, &out.ReceiverAccountID, &out.SenderAccountID, &out.Reference,
		&out.SenderName, &out.SenderBusiness,
		&out.Amount, &out.SettledAmount, &out.ReturnedAmount, &out.Currency, &out.PaymentStatus, &out.SettlementStatus,
		&out.Purpose, &out.CompletedAt, &out.CreatedAt, &out.JournalTransaction)
	if err != nil {
		return out, err
	}
	out.RemainingAmount = out.Amount - out.SettledAmount - out.ReturnedAmount
	return out, nil
}

// ListReceived returns completed payments whose receiver account belongs to user.
func (s *Service) ListReceived(ctx context.Context, user, account string) ([]ReceivedPayment, error) {
	var owned bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id
		WHERE a.id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner')`, account, user).Scan(&owned); err != nil {
		return nil, err
	}
	if !owned {
		return nil, ErrNotFound
	}
	rows, err := s.db.Query(ctx, receivedPaymentSelect+`
		WHERE p.receiver_account_id=$2::uuid AND p.status='completed' ORDER BY p.created_at DESC LIMIT 100`, user, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReceivedPayment{}
	for rows.Next() {
		item, err := scanReceivedPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// GetSettlementDetail returns the full settlement history for one received payment.
func (s *Service) GetSettlementDetail(ctx context.Context, user, account, paymentID string) (SettlementDetail, error) {
	var out SettlementDetail
	if err := s.requireReceivedPayment(ctx, user, account, paymentID); err != nil {
		return out, err
	}
	payment, err := scanReceivedPayment(s.db.QueryRow(ctx, receivedPaymentSelect+`
		WHERE p.id=$3::uuid AND p.receiver_account_id=$2::uuid`, user, account, paymentID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return out, ErrNotFound
		}
		return out, err
	}
	settlementRows, err := s.db.Query(ctx, `SELECT id::text,payment_id::text,settlement_reference,settlement_amount,returned_amount,fee_amount,tax_amount,currency,status,
		COALESCE(return_journal_transaction_id::text,''),created_at
		FROM settlements WHERE payment_id=$1::uuid ORDER BY created_at`, paymentID)
	if err != nil {
		return out, err
	}
	defer settlementRows.Close()
	out.Settlements = []SettlementRecord{}
	for settlementRows.Next() {
		var item SettlementRecord
		if err := settlementRows.Scan(&item.ID, &item.PaymentID, &item.SettlementReference, &item.SettlementAmount, &item.ReturnedAmount,
			&item.FeeAmount, &item.TaxAmount, &item.Currency, &item.Status, &item.ReturnJournal, &item.CreatedAt); err != nil {
			return out, err
		}
		out.Settlements = append(out.Settlements, item)
	}
	if err := settlementRows.Err(); err != nil {
		return out, err
	}
	returnRows, err := s.db.Query(ctx, `SELECT id::text,payment_id::text,COALESCE(settlement_id::text,''),reference,amount,currency,journal_transaction_id::text,
		sender_account_id::text,returning_account_id::text,created_at
		FROM payment_returns WHERE payment_id=$1::uuid ORDER BY created_at`, paymentID)
	if err != nil {
		return out, err
	}
	defer returnRows.Close()
	out.Returns = []ReturnRecord{}
	for returnRows.Next() {
		var item ReturnRecord
		if err := returnRows.Scan(&item.ID, &item.PaymentID, &item.SettlementID, &item.Reference, &item.Amount, &item.Currency,
			&item.JournalTransaction, &item.SenderAccountID, &item.ReturningAccountID, &item.CreatedAt); err != nil {
			return out, err
		}
		out.Returns = append(out.Returns, item)
	}
	if err := returnRows.Err(); err != nil {
		return out, err
	}
	taxRows, err := s.db.Query(ctx, `SELECT COALESCE(tc.component_code,''),COALESCE(tc.label,''),COALESCE(tc.rate_basis_points,0),COALESCE(tc.amount,0),COALESCE(tc.tax_basis,'none')
		FROM transaction_tax_components tc JOIN settlements st ON st.id=tc.settlement_id
		WHERE st.payment_id=$1::uuid ORDER BY tc.created_at`, paymentID)
	if err != nil {
		return out, err
	}
	defer taxRows.Close()
	out.TaxComponents = []BreakdownComponent{}
	for taxRows.Next() {
		var item BreakdownComponent
		if err := taxRows.Scan(&item.Code, &item.Label, &item.RateBasisPoints, &item.Amount, &item.Basis); err != nil {
			return out, err
		}
		item.Kind = "tax"
		out.TaxComponents = append(out.TaxComponents, item)
		out.TaxTotal += item.Amount
	}
	if err := taxRows.Err(); err != nil {
		return out, err
	}
	feeRows, err := s.db.Query(ctx, `SELECT COALESCE(fc.component_code,''),COALESCE(fc.label,''),COALESCE(fc.amount,0),COALESCE(fc.fee_kind,'platform_fee')
		FROM transaction_fee_components fc JOIN settlements st ON st.id=fc.settlement_id
		WHERE st.payment_id=$1::uuid ORDER BY fc.created_at`, paymentID)
	if err != nil {
		return out, err
	}
	defer feeRows.Close()
	out.FeeComponents = []BreakdownComponent{}
	for feeRows.Next() {
		var item BreakdownComponent
		var kind string
		if err := feeRows.Scan(&item.Code, &item.Label, &item.Amount, &kind); err != nil {
			return out, err
		}
		item.Kind = "fee"
		item.Basis = kind
		out.FeeComponents = append(out.FeeComponents, item)
		out.FeeTotal += item.Amount
	}
	if err := feeRows.Err(); err != nil {
		return out, err
	}

	out.Payment = payment
	out.OriginalReceived = payment.Amount
	out.TotalSettled = payment.SettledAmount
	out.TotalReturned = payment.ReturnedAmount
	out.RemainingEligible = payment.RemainingAmount
	out.UnsettledBalance = payment.RemainingAmount
	out.SenderName = payment.SenderName
	out.SenderBusiness = payment.SenderBusiness
	out.SettlementModel = SettlementModel
	switch {
	case out.TaxTotal > 0:
		out.TaxApplicable = true
		out.TaxReason = "Calculated by the configured tax engine from an enabled, versioned settlement rule."
	case len(out.TaxComponents) == 0:
		out.TaxApplicable = false
		out.TaxReason = noTaxReason
	default:
		out.TaxApplicable = false
		out.TaxReason = "Not applicable: the configured settlement rule computes zero tax for this settlement amount."
	}
	if len(out.FeeComponents) == 0 {
		out.FeeReason = noFeeReason
	}
	return out, nil
}

// PreviewSettlement validates a settlement request and returns the breakdown the
// confirmation dialog displays. It never writes financial records.
func (s *Service) PreviewSettlement(ctx context.Context, user, account, paymentID string, settleAmount int64, returnAmount *int64) (SettlementPreview, error) {
	var out SettlementPreview
	if err := s.requireReceivedPayment(ctx, user, account, paymentID); err != nil {
		return out, err
	}
	payment, err := scanReceivedPayment(s.db.QueryRow(ctx, receivedPaymentSelect+`
		WHERE p.id=$3::uuid AND p.receiver_account_id=$2::uuid`, user, account, paymentID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return out, ErrNotFound
		}
		return out, err
	}
	if payment.PaymentStatus != "completed" {
		return out, ErrNotEligibleForSettlement
	}
	eligible := payment.RemainingAmount
	settle, ret, err := resolveSettlementAmounts(eligible, settleAmount, returnAmount)
	if err != nil {
		return out, err
	}
	taxComponents, taxTotal, taxApplicable, taxReason, feeComponents, feeTotal, feeReason, err := s.settlementComponents(ctx, settle, payment.Currency)
	if err != nil {
		return out, err
	}
	out = SettlementPreview{
		PaymentID:           payment.ID,
		PaymentReference:    payment.Reference,
		SenderName:          payment.SenderName,
		SenderBusiness:      payment.SenderBusiness,
		OriginalReceived:    payment.Amount,
		EligibleRemaining:   eligible,
		SettlementAmount:    settle,
		ReturnAmount:        ret,
		TotalAccounted:      settle + ret,
		RemainingAfter:      eligible - settle - ret,
		FeeTotal:            feeTotal,
		TaxTotal:            taxTotal,
		NetSettlementAmount: settle - feeTotal - taxTotal,
		FeeComponents:       feeComponents,
		TaxComponents:       taxComponents,
		TaxApplicable:       taxApplicable,
		TaxReason:           taxReason,
		FeeReason:           feeReason,
		Currency:            payment.Currency,
		SettlementModel:     SettlementModel,
		Note:                "The settlement allocates funds already received; the remainder is returned to the sender with a compensating ledger entry. The original payment is never modified.",
	}
	return out, nil
}

// CreateSettlement records the receiver's settlement, the compensating return of
// the remainder, the ledger entries, relationships and an audit event in one
// transaction. The payment row is locked so concurrent settlements cannot
// over-allocate the eligible amount.
func (s *Service) CreateSettlement(ctx context.Context, user, account, paymentID string, settleAmount int64, returnAmount *int64, idempotencyKey string) (SettlementResult, error) {
	var out SettlementResult
	if settleAmount <= 0 || settleAmount > 100_000_000 {
		return out, fmt.Errorf("settlement_amount_cents must be a positive amount within the supported range")
	}
	if len(idempotencyKey) < 8 || len(idempotencyKey) > 128 {
		return out, fmt.Errorf("Idempotency-Key of 8-128 characters is required")
	}
	var receiverAccount *string
	err := s.db.QueryRow(ctx, `SELECT receiver_account_id::text FROM payments WHERE id=$1::uuid`, paymentID).Scan(&receiverAccount)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if receiverAccount == nil || !sameUUID(*receiverAccount, account) {
		return out, ErrNotReceiver
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)

	payment, err := scanReceivedPayment(tx.QueryRow(ctx, receivedPaymentSelect+`
		WHERE p.id=$3::uuid AND p.receiver_account_id=$2::uuid FOR UPDATE OF p`, user, account, paymentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if payment.PaymentStatus != "completed" {
		return out, ErrNotEligibleForSettlement
	}

	var existing SettlementRecord
	var existingHash string
	err = tx.QueryRow(ctx, `SELECT id::text,payment_id::text,settlement_reference,settlement_amount,returned_amount,fee_amount,tax_amount,currency,status,
		COALESCE(return_journal_transaction_id::text,''),created_at,request_hash
		FROM settlements WHERE payment_id=$1::uuid AND idempotency_key=$2`, paymentID, idempotencyKey).
		Scan(&existing.ID, &existing.PaymentID, &existing.SettlementReference, &existing.SettlementAmount, &existing.ReturnedAmount,
			&existing.FeeAmount, &existing.TaxAmount, &existing.Currency, &existing.Status, &existing.ReturnJournal, &existing.CreatedAt, &existingHash)
	if err == nil {
		if existingHash != requestHash("settlement", paymentID, settleAmount, returnAmount) {
			return out, ErrConflict
		}
		out.Settlement, out.Duplicate = existing, true
		out.Payment = payment
		if err := tx.Commit(ctx); err != nil {
			return out, err
		}
		return out, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}

	eligible := payment.RemainingAmount
	settle, ret, err := resolveSettlementAmounts(eligible, settleAmount, returnAmount)
	if err != nil {
		return out, err
	}
	taxComponents, taxTotal, _, _, feeComponents, feeTotal, _, err := s.settlementComponents(ctx, settle, payment.Currency)
	if err != nil {
		return out, err
	}
	settlementReference, err := newReference("SET")
	if err != nil {
		return out, err
	}

	var returnJournal, returnReference, returnID string
	if ret > 0 {
		returnJournal, err = postAccountTransferJournal(ctx, tx, account, payment.SenderAccountID, ret, "payment_return_to_sender",
			"Return to sender for payment "+payment.Reference)
		if err != nil {
			return out, err
		}
		returnReference, err = newReference("RET")
		if err != nil {
			return out, err
		}
	}
	var settlementID, storedReference string
	var createdAt time.Time
	err = tx.QueryRow(ctx, `INSERT INTO settlements(payment_id,receiver_account_id,receiver_user_id,settlement_amount,returned_amount,fee_amount,tax_amount,currency,settlement_reference,idempotency_key,request_hash,return_journal_transaction_id,created_by)
		VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,$9,$10,$11,NULLIF($12,'')::uuid,$3::uuid)
		ON CONFLICT(payment_id,idempotency_key) DO NOTHING
		RETURNING id::text,settlement_reference,created_at`,
		paymentID, account, user, settle, ret, feeTotal, taxTotal, payment.Currency, settlementReference, idempotencyKey,
		requestHash("settlement", paymentID, settleAmount, returnAmount), returnJournal).
		Scan(&settlementID, &storedReference, &createdAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrConflict
	}
	if err != nil {
		return out, err
	}
	if ret > 0 {
		if err := tx.QueryRow(ctx, `INSERT INTO payment_returns(payment_id,settlement_id,sender_account_id,returning_account_id,amount,currency,reference,journal_transaction_id)
			VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7,$8::uuid) RETURNING id::text`,
			paymentID, settlementID, payment.SenderAccountID, account, ret, payment.Currency, returnReference, returnJournal).
			Scan(&returnID); err != nil {
			return out, err
		}
	}
	for _, component := range taxComponents {
		if _, err := tx.Exec(ctx, `INSERT INTO transaction_tax_components(settlement_id,component_code,label,rate_basis_points,amount,currency,tax_basis)
			VALUES($1::uuid,$2,$3,$4,$5,$6,COALESCE(NULLIF($7,''),'none'))`,
			settlementID, component.Code, component.Label, component.RateBasisPoints, component.Amount, payment.Currency, component.Basis); err != nil {
			return out, err
		}
	}
	for _, component := range feeComponents {
		if _, err := tx.Exec(ctx, `INSERT INTO transaction_fee_components(settlement_id,component_code,label,fee_kind,amount,currency)
			VALUES($1::uuid,$2,$3,COALESCE(NULLIF($4,''),'platform_fee'),$5,$6)`,
			settlementID, component.Code, component.Label, component.Basis, component.Amount, payment.Currency); err != nil {
			return out, err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO transaction_relationships(source_type,source_id,target_type,target_id,relationship)
		VALUES('settlement',$1::uuid,'payment',$2::uuid,'settlement_allocation')
		ON CONFLICT DO NOTHING`, settlementID, paymentID); err != nil {
		return out, err
	}
	if ret > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO transaction_relationships(source_type,source_id,target_type,target_id,relationship) VALUES
			('payment_return',$1::uuid,'payment',$2::uuid,'return_to_sender'),
			('settlement',$3::uuid,'payment_return',$1::uuid,'remainder_return'),
			('journal_transaction',$4::uuid,'payment',$2::uuid,'return_journal')
			ON CONFLICT DO NOTHING`, returnID, paymentID, settlementID, returnJournal); err != nil {
			return out, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE payments SET
		settled_amount=settled_amount+$2,
		returned_amount=returned_amount+$3,
		settlement_status=CASE WHEN settled_amount+$2+returned_amount+$3>=amount THEN 'fully_settled' ELSE 'partially_settled' END,
		updated_at=NOW()
		WHERE id=$1::uuid`, paymentID, settle, ret); err != nil {
		return out, err
	}
	auditDetails, err := json.Marshal(map[string]any{
		"settlement_id":           settlementID,
		"settlement_reference":    settlementReference,
		"settlement_amount_cents": settle,
		"return_amount_cents":     ret,
		"payment_reference":       payment.Reference,
		"return_journal_id":       returnJournal,
		"settlement_model":        SettlementModel,
	})
	if err != nil {
		return out, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_logs(actor_user_id,action,entity_type,entity_id,details)
		VALUES($1::uuid,'payment.settlement.confirmed','payment',$2::uuid,$3::jsonb)`, user, paymentID, string(auditDetails)); err != nil {
		return out, err
	}
	if err := tx.Commit(ctx); err != nil {
		return out, err
	}
	out.Settlement = SettlementRecord{
		ID:                  settlementID,
		PaymentID:           paymentID,
		SettlementReference: storedReference,
		SettlementAmount:    settle,
		ReturnedAmount:      ret,
		FeeAmount:           feeTotal,
		TaxAmount:           taxTotal,
		Currency:            payment.Currency,
		Status:              "completed",
		ReturnJournal:       returnJournal,
		CreatedAt:           createdAt,
	}
	payment.SettledAmount += settle
	payment.ReturnedAmount += ret
	payment.RemainingAmount = payment.Amount - payment.SettledAmount - payment.ReturnedAmount
	if payment.RemainingAmount == 0 {
		payment.SettlementStatus = "fully_settled"
	} else {
		payment.SettlementStatus = "partially_settled"
	}
	out.Payment = payment
	return out, nil
}

func (s *Service) requireReceivedPayment(ctx context.Context, user, account, paymentID string) error {
	var receiverAccount *string
	err := s.db.QueryRow(ctx, `SELECT receiver_account_id::text FROM payments WHERE id=$1::uuid`, paymentID).Scan(&receiverAccount)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if receiverAccount == nil || !sameUUID(*receiverAccount, account) {
		return ErrNotReceiver
	}
	var owned bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id
		WHERE a.id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner')`, account, user).Scan(&owned); err != nil {
		return err
	}
	if !owned {
		return ErrNotFound
	}
	return nil
}

// sameUUID compares UUIDs independent of dash placement so API path params
// (often dashless) match PostgreSQL's canonical text rendering.
func sameUUID(a, b string) bool {
	normalize := func(value string) string {
		return strings.ReplaceAll(strings.ToLower(value), "-", "")
	}
	left, right := normalize(a), normalize(b)
	return left != "" && left == right
}

// resolveSettlementAmounts enforces settled+returned <= eligible. When the
// caller omits the return amount the remainder is returned in full, matching
// the settlement confirmation flow.
func resolveSettlementAmounts(eligible, settle int64, ret *int64) (int64, int64, error) {
	if settle <= 0 {
		return 0, 0, fmt.Errorf("settlement_amount_cents must be positive")
	}
	if settle > eligible {
		return 0, 0, ErrSettlementExceedsEligible
	}
	if ret == nil {
		return settle, eligible - settle, nil
	}
	if *ret < 0 {
		return 0, 0, fmt.Errorf("return_amount_cents must not be negative")
	}
	if settle+*ret > eligible {
		return 0, 0, ErrSettlementExceedsEligible
	}
	return settle, *ret, nil
}

const noTaxReason = "Not applicable: no enabled, applicable tax rule is configured for settlements, so no tax was calculated."
const noFeeReason = "Not applicable: no platform or payment processing fee is configured for settlements."

// settlementComponents calculates tax through the configured tax engine and
// reports fees separately. No rate is ever invented: without a configured rule
// the tax total is zero with an explicit reason.
func (s *Service) settlementComponents(ctx context.Context, settlementAmount int64, currency string) (taxComponents []BreakdownComponent, taxTotal int64, taxApplicable bool, taxReason string, feeComponents []BreakdownComponent, feeTotal int64, feeReason string, err error) {
	taxComponents, feeComponents = []BreakdownComponent{}, []BreakdownComponent{}
	taxReason, feeReason = noTaxReason, noFeeReason
	var rateBps int64
	var rawComponents []byte
	var rounding, taxBasis, jurisdiction string
	queryErr := s.db.QueryRow(ctx, `SELECT v.rate_basis_points,v.components,v.rounding_mode,r.tax_basis,j.code
		FROM tax_rules r
		JOIN tax_jurisdictions j ON j.id=r.jurisdiction_id AND j.enabled
		JOIN tax_rule_versions v ON v.tax_rule_id=r.id AND v.active
		WHERE r.transaction_type='settlement'
			AND r.valid_from<=CURRENT_DATE AND (r.valid_to IS NULL OR r.valid_to>=CURRENT_DATE)
		ORDER BY r.created_at DESC LIMIT 1`).
		Scan(&rateBps, &rawComponents, &rounding, &taxBasis, &jurisdiction)
	if errors.Is(queryErr, pgx.ErrNoRows) {
		return taxComponents, 0, false, taxReason, feeComponents, 0, feeReason, nil
	}
	if queryErr != nil {
		return nil, 0, false, "", nil, 0, "", queryErr
	}
	if taxBasis == "none" {
		taxReason = "Not applicable: the configured settlement rule records no taxable basis."
		return taxComponents, 0, false, taxReason, feeComponents, 0, feeReason, nil
	}
	var configured []taxpkg.Component
	if len(rawComponents) > 0 {
		_ = json.Unmarshal(rawComponents, &configured)
	}
	if len(configured) == 0 && rateBps > 0 {
		configured = []taxpkg.Component{{Code: "SETTLEMENT_TAX", Label: jurisdiction + " settlement tax", RateBasisPoints: rateBps}}
	}
	if len(configured) == 0 {
		taxReason = "Not applicable: the configured settlement rule has a zero rate."
		return taxComponents, 0, false, taxReason, feeComponents, 0, feeReason, nil
	}
	applied, total, calcErr := taxpkg.Calculate(settlementAmount, configured, rounding)
	if calcErr != nil {
		return nil, 0, false, "", nil, 0, "", fmt.Errorf("configured tax rule could not be applied: %w", calcErr)
	}
	for _, item := range applied {
		taxComponents = append(taxComponents, BreakdownComponent{
			Code: item.Code, Label: item.Label, Kind: "tax",
			RateBasisPoints: item.RateBasisPoints, Amount: item.Amount, Basis: taxBasis,
		})
	}
	if total == 0 {
		taxReason = "Not applicable: the configured rule computes zero tax for this settlement amount."
		return taxComponents, 0, false, taxReason, feeComponents, 0, feeReason, nil
	}
	return taxComponents, total, true, "Calculated by the configured tax engine from an enabled, versioned settlement rule.", feeComponents, 0, feeReason, nil
}
