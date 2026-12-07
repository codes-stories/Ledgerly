package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	beneficiarypkg "github.com/codes-stories/ledgerly/internal/beneficiary"
	"github.com/codes-stories/ledgerly/internal/config"
	flowpkg "github.com/codes-stories/ledgerly/internal/flow"
	"github.com/codes-stories/ledgerly/internal/ledger"
	paymentpkg "github.com/codes-stories/ledgerly/internal/payment"
	tokenpkg "github.com/codes-stories/ledgerly/internal/token"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Acceptance suite for receiver-controlled settlement, OPERATIONS read-only
// enforcement, the user financial explorer, and the shared read-only flow
// visualizations. Runs against a real PostgreSQL schema when TEST_DATABASE_URL
// is set; otherwise every case is skipped.

const acceptanceJWTSecret = "acceptance-test-secret-0123456789abcdef0123"

type acceptanceEnv struct {
	t      *testing.T
	db     *pgxpool.Pool
	router http.Handler

	senderToken     string
	receiverToken   string
	opsToken        string
	senderUser      string
	senderAccount   string
	receiverUser    string
	receiverAccount string
	opsUserID       string

	ledgerSvc *ledger.Service
	paySvc    *paymentpkg.Service

	payment1   string // completed, $100.00, receiver settles below
	payment2   string // completed mid-suite, $50.00, partial then full
	payment3   string // completed, $30.00, concurrent settlement race
	payment4   string // completed, $100.00, taxed settlement
	journal1   string
	reference1 string
}

func TestAcceptance(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run acceptance tests")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if err := admin.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	schema := "ledgerly_acceptance_" + acceptanceID()
	if _, err := admin.Exec(ctx, `CREATE SCHEMA "`+schema+`"`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(ctx, `DROP SCHEMA "`+schema+`" CASCADE`) }()
	pc, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	pc.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pc.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	db, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{
		"000001_init.up.sql", "000002_ledger.up.sql", "000003_user_roles.up.sql",
		"000004_cards.up.sql", "000005_payments.up.sql", "000006_stripe_funding.up.sql",
		"000007_plaid.up.sql", "000008_operations.up.sql", "000009_lifecycle_failures.up.sql",
		"000010_recipient_settlement_invoice.up.sql", "000011_receiver_settlement.up.sql",
		"000012_reconciliation_classification.up.sql",
	} {
		sql, err := os.ReadFile("../../migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	env := &acceptanceEnv{t: t, db: db, ledgerSvc: ledger.New(db), paySvc: paymentpkg.New(db, paymentpkg.SimulatedProvider{})}
	env.seed(ctx)

	cfg := config.Config{
		AppEnv:          "test",
		Port:            "0",
		DatabaseURL:     dsn,
		JWTSecret:       acceptanceJWTSecret,
		WebOrigin:       "",
		DBHealthTimeout: time.Second,
	}
	env.router = buildRouter(cfg, db)
	env.senderToken = mustToken(t, env.senderUser, "owner")
	env.receiverToken = mustToken(t, env.receiverUser, "owner")
	env.opsToken = mustToken(t, env.opsUserID, "ops")

	t.Run("received list requires receiver ownership", env.testReceivedList)
	t.Run("settlement detail enforces receiver access", env.testSettlementDetailAccess)
	t.Run("pending payment is not eligible for settlement", env.testPendingNotEligible)
	t.Run("preview computes remainder return and validates bounds", env.testPreview)
	t.Run("settlement clears remainder idempotently", env.testCreateSettlement)
	t.Run("partial then full settlement on second payment", env.testPartialSettlement)
	t.Run("concurrent settlements cannot over-allocate", env.testConcurrentSettlement)
	t.Run("configured tax rule applies through engine", env.testTaxRule)
	t.Run("invoice creation applies configured tax and supports review", env.testInvoice)
	t.Run("operations mutations are rejected with 403", env.testOpsReadOnly)
	t.Run("operations user explorer", env.testOpsExplorer)
	t.Run("shared flow visualizations", env.testFlow)
	t.Run("authentication is required", env.testAuthRequired)
}

// opsUserID is set during seeding for the operations user.
func (e *acceptanceEnv) seed(ctx context.Context) {
	e.t.Helper()
	e.senderUser, e.senderAccount = e.seedOwner(ctx, "Sender LLC", "sender", "Sender Owner")
	e.receiverUser, e.receiverAccount = e.seedOwner(ctx, "Receiver LLC", "receiver", "Receiver Owner")
	e.opsUserID = acceptanceID()
	if _, err := e.db.Exec(ctx, `INSERT INTO users(id,email,password_hash,full_name,role) VALUES($1,$2,'unused','Ops Reviewer','ops')`,
		e.opsUserID, "ops-"+e.opsUserID+"@example.test"); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.ledgerSvc.Fund(ctx, e.senderUser, e.senderAccount, "acceptance-fund-0001", 200000); err != nil {
		e.t.Fatal(err)
	}
	beneSvc := beneficiarypkg.New(e.db)
	var receiverNumber, receiverEmail string
	if err := e.db.QueryRow(ctx, `SELECT a.account_number,u.email FROM accounts a
		JOIN business_members bm ON bm.business_id=a.business_id AND bm.user_id=$1::uuid
		JOIN users u ON u.id=bm.user_id WHERE a.id=$2::uuid`, e.receiverUser, e.receiverAccount).Scan(&receiverNumber, &receiverEmail); err != nil {
		e.t.Fatal(err)
	}
	bene, err := beneSvc.Verify(ctx, e.senderUser, e.senderAccount, beneficiarypkg.VerifyInput{
		Email: receiverEmail, Name: "Receiver Owner", Destination: receiverNumber,
	})
	if err != nil || bene.VerificationStatus != "ledgerly_account_verified" {
		e.t.Fatalf("internal beneficiary verification failed: %+v err=%v", bene, err)
	}
	e.payment1, e.journal1, e.reference1 = e.completePayment(ctx, bene.ID, 10000, "acceptance-pay-0001", "Invoice INV-1001")
	e.payment1, e.journal1 = normUUID(e.payment1), normUUID(e.journal1)
	e.payment2 = normUUID(e.confirmPayment(ctx, bene.ID, 5000, "acceptance-pay-0002", "Invoice INV-1002"))
	e.payment3, _, _ = e.completePayment(ctx, bene.ID, 3000, "acceptance-pay-0003", "Invoice INV-1003")
	e.payment3 = normUUID(e.payment3)
}

func (e *acceptanceEnv) seedOwner(ctx context.Context, business, suffix, name string) (userID, accountID string) {
	e.t.Helper()
	userID = acceptanceID()
	accountID = acceptanceID()
	businessID := acceptanceID()
	if _, err := e.db.Exec(ctx, `INSERT INTO users(id,email,password_hash,full_name) VALUES($1,$2,'unused',$3)`,
		userID, suffix+"-"+userID+"@example.test", name); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.db.Exec(ctx, `INSERT INTO businesses(id,legal_name,display_name) VALUES($1,$2,$2)`, businessID, business); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.db.Exec(ctx, `INSERT INTO business_members(business_id,user_id,role) VALUES($1,$2,'owner')`, businessID, userID); err != nil {
		e.t.Fatal(err)
	}
	number := "LDG-" + strings.ToUpper(strings.ReplaceAll(userID, "-", "")[:12])
	if _, err := e.db.Exec(ctx, `INSERT INTO accounts(id,business_id,account_number) VALUES($1,$2,$3)`, accountID, businessID, number); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.db.Exec(ctx, `INSERT INTO ledger_accounts(account_id,code,name,account_type,normal_balance) VALUES($1,$2,'Customer funds','liability','credit')`,
		accountID, "CUST-"+accountID); err != nil {
		e.t.Fatal(err)
	}
	return userID, accountID
}

func (e *acceptanceEnv) completePayment(ctx context.Context, beneficiaryID string, amount int64, key, purpose string) (paymentID, journalID, reference string) {
	e.t.Helper()
	paymentID = e.confirmPayment(ctx, beneficiaryID, amount, key, purpose)
	completed, err := e.paySvc.Complete(ctx, e.senderUser, e.senderAccount, paymentID, key+"-complete")
	if err != nil {
		e.t.Fatal(err)
	}
	return paymentID, completed.JournalTransaction, completed.Reference
}

func (e *acceptanceEnv) confirmPayment(ctx context.Context, beneficiaryID string, amount int64, key, purpose string) string {
	e.t.Helper()
	preview, err := e.paySvc.PreviewPayment(ctx, e.senderUser, e.senderAccount, beneficiaryID, purpose, "", amount)
	if err != nil {
		e.t.Fatal(err)
	}
	confirmed, err := e.paySvc.ConfirmPayment(ctx, e.senderUser, e.senderAccount, preview.ConfirmationID)
	if err != nil {
		e.t.Fatal(err)
	}
	return confirmed.ID
}

func mustToken(t *testing.T, userID, role string) string {
	t.Helper()
	tok, err := tokenpkg.IssueToken(userID, role, acceptanceJWTSecret, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func acceptanceID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

// normUUID normalizes any UUID rendering (dashed or not) for comparisons
// against the dashless ids used by this test.
func normUUID(value any) string {
	text, _ := value.(string)
	return strings.ReplaceAll(strings.ToLower(text), "-", "")
}

func (e *acceptanceEnv) do(method, path, token string, body any, headers map[string]string) (int, []byte) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func decodeInto[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, raw)
	}
	return out
}

func (e *acceptanceEnv) mustStatus(t *testing.T, want int, code int, raw []byte) {
	t.Helper()
	if code != want {
		t.Fatalf("expected status %d, got %d; body=%s", want, code, raw)
	}
}

func (e *acceptanceEnv) assertBalance(t *testing.T, user, account string, ledgerCents, holds, available int64) {
	t.Helper()
	b, err := e.ledgerSvc.Balance(context.Background(), user, account)
	if err != nil {
		t.Fatal(err)
	}
	if b.LedgerBalance != ledgerCents || b.ActiveHolds != holds || b.AvailableBalance != available {
		t.Fatalf("balance mismatch for %s: want ledger=%d holds=%d available=%d; got %+v",
			account, ledgerCents, holds, available, b)
	}
}

// --- 1. received payments list ---------------------------------------------

func (e *acceptanceEnv) testReceivedList(t *testing.T) {
	code, raw := e.do(http.MethodGet, "/api/v1/accounts/"+e.receiverAccount+"/payments/received", e.receiverToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	list := decodeInto[struct {
		Payments []paymentpkg.ReceivedPayment `json:"payments"`
	}](t, raw)
	// payment1 and payment3 are completed at seed time.
	if len(list.Payments) != 2 {
		t.Fatalf("expected two received payments, got %d", len(list.Payments))
	}
	var got *paymentpkg.ReceivedPayment
	for i := range list.Payments {
		if normUUID(list.Payments[i].ID) == e.payment1 {
			got = &list.Payments[i]
		}
	}
	if got == nil {
		t.Fatalf("payment1 missing from received list: %+v", list.Payments)
	}
	if got.Amount != 10000 || got.RemainingAmount != 10000 || got.SettlementStatus != "unsettled" {
		t.Fatalf("unexpected received payment: %+v", got)
	}
	if got.SenderName == "" || got.Reference == "" {
		t.Fatalf("sender identity missing from received payment: %+v", got)
	}

	// The sender sees an empty received list for their own account.
	code, raw = e.do(http.MethodGet, "/api/v1/accounts/"+e.senderAccount+"/payments/received", e.senderToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	if got := decodeInto[struct {
		Payments []paymentpkg.ReceivedPayment `json:"payments"`
	}](t, raw); len(got.Payments) != 0 {
		t.Fatalf("sender should not appear as a receiver: %+v", got.Payments)
	}

	// The sender cannot enumerate the receiver's account.
	code, raw = e.do(http.MethodGet, "/api/v1/accounts/"+e.receiverAccount+"/payments/received", e.senderToken, nil, nil)
	e.mustStatus(t, 404, code, raw)

	// Operations cannot use owner received-payment endpoints at all.
	code, raw = e.do(http.MethodGet, "/api/v1/accounts/"+e.receiverAccount+"/payments/received", e.opsToken, nil, nil)
	e.mustStatus(t, 403, code, raw)
}

// --- 2. settlement detail access -------------------------------------------

func (e *acceptanceEnv) testSettlementDetailAccess(t *testing.T) {
	path := "/api/v1/accounts/" + e.receiverAccount + "/payments/" + e.payment1 + "/settlement"
	code, raw := e.do(http.MethodGet, path, e.receiverToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	detail := decodeInto[paymentpkg.SettlementDetail](t, raw)
	if detail.Payment.Amount != 10000 || detail.OriginalReceived != 10000 || detail.RemainingEligible != 10000 {
		t.Fatalf("unexpected detail totals: %+v", detail)
	}
	if detail.SettlementModel != paymentpkg.SettlementModel {
		t.Fatalf("settlement model missing: %+v", detail)
	}
	if detail.TaxApplicable || detail.TaxTotal != 0 || detail.TaxReason == "" {
		t.Fatalf("tax must be explicitly not-applicable with a reason: %+v", detail)
	}
	if detail.FeeTotal != 0 || detail.FeeReason == "" {
		t.Fatalf("fees must be explicitly not-applicable with a reason: %+v", detail)
	}
	if detail.Settlements == nil || detail.Returns == nil {
		t.Fatalf("settlement/returns arrays must be present, got %+v", detail)
	}

	// Sender with their own account path: not the receiver.
	senderPath := "/api/v1/accounts/" + e.senderAccount + "/payments/" + e.payment1 + "/settlement"
	code, raw = e.do(http.MethodGet, senderPath, e.senderToken, nil, nil)
	e.mustStatus(t, 403, code, raw)

	// Sender with the receiver account path: not an owner.
	code, raw = e.do(http.MethodGet, path, e.senderToken, nil, nil)
	e.mustStatus(t, 404, code, raw)

	// Unknown payment id.
	unknown := "/api/v1/accounts/" + e.receiverAccount + "/payments/" + acceptanceID() + "/settlement"
	code, raw = e.do(http.MethodGet, unknown, e.receiverToken, nil, nil)
	e.mustStatus(t, 404, code, raw)
}

// --- 3. pending payment not eligible ---------------------------------------

func (e *acceptanceEnv) testPendingNotEligible(t *testing.T) {
	// payment2 was confirmed but not completed at seed time.
	path := "/api/v1/accounts/" + e.receiverAccount + "/payments/" + e.payment2 + "/settlements/preview"
	code, raw := e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 1000}, nil)
	e.mustStatus(t, 409, code, raw)

	// Completing it here makes it available for the partial-settlement subtest.
	complete := "/api/v1/accounts/" + e.senderAccount + "/payments/" + e.payment2 + "/complete"
	code, raw = e.do(http.MethodPost, complete, e.senderToken, map[string]string{"provider_event_id": "acceptance-complete-pay2"}, nil)
	e.mustStatus(t, 201, code, raw)

	code, raw = e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 1000}, nil)
	e.mustStatus(t, 200, code, raw)
}

// --- 4. preview math and validation ----------------------------------------

func (e *acceptanceEnv) testPreview(t *testing.T) {
	path := "/api/v1/accounts/" + e.receiverAccount + "/payments/" + e.payment1 + "/settlements/preview"

	code, raw := e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 8000}, nil)
	e.mustStatus(t, 200, code, raw)
	preview := decodeInto[paymentpkg.SettlementPreview](t, raw)
	if preview.SettlementAmount != 8000 || preview.ReturnAmount != 2000 {
		t.Fatalf("expected $80 settle + $20 return, got settle=%d return=%d", preview.SettlementAmount, preview.ReturnAmount)
	}
	if preview.TotalAccounted != 10000 || preview.RemainingAfter != 0 || preview.NetSettlementAmount != 8000 {
		t.Fatalf("unexpected preview accounting: %+v", preview)
	}
	if preview.TaxApplicable || preview.TaxTotal != 0 || preview.TaxReason == "" || preview.FeeReason == "" {
		t.Fatalf("tax/fee breakdown missing explicit not-applicable state: %+v", preview)
	}
	if preview.SettlementModel != paymentpkg.SettlementModel || preview.Note == "" {
		t.Fatalf("settlement model/note missing: %+v", preview)
	}

	// Explicit partial return within bounds.
	ret := int64(4000)
	code, raw = e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 6000, "return_amount_cents": ret}, nil)
	e.mustStatus(t, 200, code, raw)
	if p := decodeInto[paymentpkg.SettlementPreview](t, raw); p.SettlementAmount != 6000 || p.ReturnAmount != 4000 || p.RemainingAfter != 0 {
		t.Fatalf("unexpected partial preview: %+v", p)
	}

	// Over-settlement is rejected.
	code, raw = e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 10001}, nil)
	e.mustStatus(t, 422, code, raw)

	// settle + return exceeding eligible is rejected.
	code, raw = e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 6000, "return_amount_cents": 5000}, nil)
	e.mustStatus(t, 422, code, raw)

	// Non-positive settlement is rejected.
	code, raw = e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 0}, nil)
	e.mustStatus(t, 400, code, raw)

	// Sender cannot preview against their own (non-receiver) account.
	senderPath := "/api/v1/accounts/" + e.senderAccount + "/payments/" + e.payment1 + "/settlements/preview"
	code, raw = e.do(http.MethodPost, senderPath, e.senderToken, map[string]int64{"settlement_amount_cents": 1000}, nil)
	e.mustStatus(t, 403, code, raw)
}

// --- 5. create settlement, idempotency, ledger invariants ------------------

func (e *acceptanceEnv) testCreateSettlement(t *testing.T) {
	path := "/api/v1/accounts/" + e.receiverAccount + "/payments/" + e.payment1 + "/settlements"
	key := "acceptance-settle-0001"

	code, raw := e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 8000},
		map[string]string{"Idempotency-Key": key})
	e.mustStatus(t, 201, code, raw)
	result := decodeInto[paymentpkg.SettlementResult](t, raw)
	if result.Duplicate || result.Settlement.SettlementAmount != 8000 || result.Settlement.ReturnedAmount != 2000 {
		t.Fatalf("unexpected settlement result: %+v", result)
	}
	if result.Payment.SettlementStatus != "fully_settled" || result.Payment.RemainingAmount != 0 {
		t.Fatalf("payment should be fully settled: %+v", result.Payment)
	}
	if result.Settlement.ReturnJournal == "" {
		t.Fatalf("compensating return journal missing: %+v", result.Settlement)
	}

	// Idempotent replay with the same payload returns the same record.
	code, raw = e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 8000},
		map[string]string{"Idempotency-Key": key})
	e.mustStatus(t, 200, code, raw)
	replay := decodeInto[paymentpkg.SettlementResult](t, raw)
	if !replay.Duplicate || replay.Settlement.ID != result.Settlement.ID {
		t.Fatalf("replay was not idempotent: %+v", replay)
	}

	// Same key with a different payload is a conflict.
	code, raw = e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 7000},
		map[string]string{"Idempotency-Key": key})
	e.mustStatus(t, 409, code, raw)

	// Missing or too-short idempotency key is rejected.
	code, raw = e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 1000}, nil)
	e.mustStatus(t, 400, code, raw)
	code, raw = e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 1000},
		map[string]string{"Idempotency-Key": "short"})
	e.mustStatus(t, 400, code, raw)

	// Nothing eligible remains: a fresh key cannot over-settle.
	code, raw = e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 100},
		map[string]string{"Idempotency-Key": "acceptance-settle-0002"})
	e.mustStatus(t, 422, code, raw)

	// Ledger invariants: settlement never debits the receiver a second time;
	// the return moves only the unsettled remainder back to the sender.
	// Seed state: receiver holds payment1+payment3 ($130) and payment2 ($50)
	// completed in the pending subtest, so $180 before this settlement.
	e.assertBalance(t, e.receiverUser, e.receiverAccount, 16000, 0, 16000)
	e.assertBalance(t, e.senderUser, e.senderAccount, 184000, 0, 184000)

	// Persisted relationships, return record and audit trail.
	var relationships int
	if err := e.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM transaction_relationships
		WHERE (source_type='settlement' AND source_id=$1::uuid) OR (target_type='payment' AND target_id=$2::uuid)`,
		result.Settlement.ID, e.payment1).Scan(&relationships); err != nil {
		t.Fatal(err)
	}
	if relationships < 3 {
		t.Fatalf("expected settlement/return/journal relationships, got %d", relationships)
	}
	var returned int64
	if err := e.db.QueryRow(context.Background(), `SELECT amount FROM payment_returns WHERE payment_id=$1::uuid`, e.payment1).Scan(&returned); err != nil {
		t.Fatal(err)
	}
	if returned != 2000 {
		t.Fatalf("expected $20 return record, got %d", returned)
	}
	var audits int
	if err := e.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE action='payment.settlement.confirmed' AND replace(entity_id,'-','')=$1`,
		e.payment1).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 1 {
		t.Fatalf("expected one settlement audit entry, got %d", audits)
	}

	// Settlement history is immutable.
	if _, err := e.db.Exec(context.Background(), `UPDATE settlements SET settlement_amount=1 WHERE id=$1::uuid`, result.Settlement.ID); err == nil {
		t.Fatal("settlement rows must be immutable")
	}
	if _, err := e.db.Exec(context.Background(), `DELETE FROM payment_returns WHERE payment_id=$1::uuid`, e.payment1); err == nil {
		t.Fatal("payment return rows must be immutable")
	}

	// Provider return is blocked once settlement history exists.
	if _, err := e.paySvc.Return(context.Background(), e.senderUser, e.senderAccount, e.payment1, "acceptance-return-after-settle"); !errors.Is(err, paymentpkg.ErrInvalidState) {
		t.Fatalf("expected provider return to be rejected after settlement, got %v", err)
	}
	code, raw = e.do(http.MethodPost, "/api/v1/accounts/"+e.senderAccount+"/payments/"+e.payment1+"/return",
		e.senderToken, map[string]string{"provider_event_id": "acceptance-return-http-01"}, nil)
	e.mustStatus(t, 409, code, raw)

	// Detail reflects the settled state.
	code, raw = e.do(http.MethodGet, "/api/v1/accounts/"+e.receiverAccount+"/payments/"+e.payment1+"/settlement", e.receiverToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	detail := decodeInto[paymentpkg.SettlementDetail](t, raw)
	if detail.TotalSettled != 8000 || detail.TotalReturned != 2000 || detail.RemainingEligible != 0 || detail.UnsettledBalance != 0 {
		t.Fatalf("unexpected post-settlement detail: %+v", detail)
	}
	if len(detail.Settlements) != 1 || len(detail.Returns) != 1 {
		t.Fatalf("expected one settlement and one return: %+v", detail)
	}
}

// --- 6. partial then full settlement ---------------------------------------

func (e *acceptanceEnv) testPartialSettlement(t *testing.T) {
	path := "/api/v1/accounts/" + e.receiverAccount + "/payments/" + e.payment2 + "/settlements"

	code, raw := e.do(http.MethodPost, path+"/preview", e.receiverToken,
		map[string]int64{"settlement_amount_cents": 1500, "return_amount_cents": 1000}, nil)
	e.mustStatus(t, 200, code, raw)
	preview := decodeInto[paymentpkg.SettlementPreview](t, raw)
	if preview.TotalAccounted != 2500 || preview.RemainingAfter != 2500 || preview.EligibleRemaining != 5000 {
		t.Fatalf("unexpected partial preview: %+v", preview)
	}

	code, raw = e.do(http.MethodPost, path, e.receiverToken,
		map[string]int64{"settlement_amount_cents": 1500, "return_amount_cents": 1000},
		map[string]string{"Idempotency-Key": "acceptance-settle-0003"})
	e.mustStatus(t, 201, code, raw)
	result := decodeInto[paymentpkg.SettlementResult](t, raw)
	if result.Payment.SettlementStatus != "partially_settled" || result.Payment.RemainingAmount != 2500 {
		t.Fatalf("expected partially settled payment: %+v", result.Payment)
	}

	// More than the remainder is rejected.
	code, raw = e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 3000},
		map[string]string{"Idempotency-Key": "acceptance-settle-0004"})
	e.mustStatus(t, 422, code, raw)

	// Settling the exact remainder with no explicit return clears the balance.
	code, raw = e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 2500},
		map[string]string{"Idempotency-Key": "acceptance-settle-0005"})
	e.mustStatus(t, 201, code, raw)
	final := decodeInto[paymentpkg.SettlementResult](t, raw)
	if final.Payment.SettlementStatus != "fully_settled" || final.Settlement.ReturnedAmount != 0 || final.Payment.RemainingAmount != 0 {
		t.Fatalf("expected full clearance: %+v", final)
	}

	// payment2: +$50 received, $15 settled + $10 returned + $25 settled.
	e.assertBalance(t, e.receiverUser, e.receiverAccount, 15000, 0, 15000)
	e.assertBalance(t, e.senderUser, e.senderAccount, 185000, 0, 185000)
}

// --- 7. concurrent settlement race -----------------------------------------

func (e *acceptanceEnv) testConcurrentSettlement(t *testing.T) {
	path := "/api/v1/accounts/" + e.receiverAccount + "/payments/" + e.payment3 + "/settlements"
	codes := make(chan int, 2)
	bodies := make(chan []byte, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			code, raw := e.do(http.MethodPost, path, e.receiverToken, map[string]int64{"settlement_amount_cents": 2000},
				map[string]string{"Idempotency-Key": fmt.Sprintf("acceptance-race-%02d", i)})
			codes <- code
			bodies <- raw
		}(i)
	}
	close(start)
	wg.Wait()
	close(codes)
	close(bodies)
	var created, rejected int
	for code := range codes {
		switch code {
		case 201:
			created++
		case 422:
			rejected++
		default:
			t.Fatalf("unexpected concurrent status %d", code)
		}
	}
	for raw := range bodies {
		if len(raw) == 0 {
			t.Fatal("empty concurrent response body")
		}
	}
	if created != 1 || rejected != 1 {
		t.Fatalf("expected exactly one settlement and one 422, got created=%d rejected=%d", created, rejected)
	}
	// $30 received: $20 settled + $10 returned; receiver balance 12000+3000-1000.
	e.assertBalance(t, e.receiverUser, e.receiverAccount, 14000, 0, 14000)
	e.assertBalance(t, e.senderUser, e.senderAccount, 186000, 0, 186000)
	var settled, returned int64
	if err := e.db.QueryRow(context.Background(), `SELECT settled_amount,returned_amount FROM payments WHERE id=$1::uuid`, e.payment3).Scan(&settled, &returned); err != nil {
		t.Fatal(err)
	}
	if settled != 2000 || returned != 1000 {
		t.Fatalf("unexpected settlement split: settled=%d returned=%d", settled, returned)
	}
}

// --- 8. configured tax rule -------------------------------------------------

func (e *acceptanceEnv) testTaxRule(t *testing.T) {
	ctx := context.Background()
	if _, err := e.db.Exec(ctx, `INSERT INTO tax_jurisdictions(code,display_name,currency,enabled) VALUES('ACC','Acceptance Jurisdiction','USD',true)`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(ctx, `INSERT INTO tax_rules(jurisdiction_id,rule_key,transaction_type,tax_basis,valid_from)
		SELECT id,'settlement_tax','settlement','service_fee',CURRENT_DATE FROM tax_jurisdictions WHERE code='ACC'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(ctx, `INSERT INTO tax_rule_versions(tax_rule_id,version,rate_basis_points,components,rounding_mode,active,created_by)
		SELECT r.id,1,200,'[]'::jsonb,'half_up',true,$1 FROM tax_rules r JOIN tax_jurisdictions j ON j.id=r.jurisdiction_id WHERE j.code='ACC'`, e.senderUser); err != nil {
		t.Fatal(err)
	}

	beneID := e.lookupBeneficiary(ctx)
	paymentID, _, _ := e.completePayment(ctx, beneID, 10000, "acceptance-pay-0004", "Taxed invoice INV-1004")
	previewPath := "/api/v1/accounts/" + e.receiverAccount + "/payments/" + paymentID + "/settlements/preview"
	code, raw := e.do(http.MethodPost, previewPath, e.receiverToken, map[string]int64{"settlement_amount_cents": 5000}, nil)
	e.mustStatus(t, 200, code, raw)
	preview := decodeInto[paymentpkg.SettlementPreview](t, raw)
	if !preview.TaxApplicable || preview.TaxTotal != 100 || len(preview.TaxComponents) != 1 {
		t.Fatalf("expected $5.00 tax at 2%% on $50 settlement: %+v", preview)
	}
	if preview.NetSettlementAmount != 4900 || preview.FeeTotal != 0 || preview.FeeReason == "" {
		t.Fatalf("fees must stay zero with a reason; net must subtract tax: %+v", preview)
	}

	code, raw = e.do(http.MethodPost, "/api/v1/accounts/"+e.receiverAccount+"/payments/"+paymentID+"/settlements",
		e.receiverToken, map[string]int64{"settlement_amount_cents": 5000},
		map[string]string{"Idempotency-Key": "acceptance-settle-tax-01"})
	e.mustStatus(t, 201, code, raw)
	result := decodeInto[paymentpkg.SettlementResult](t, raw)
	if result.Settlement.TaxAmount != 100 || result.Settlement.FeeAmount != 0 {
		t.Fatalf("settlement tax/fee totals wrong: %+v", result.Settlement)
	}

	code, raw = e.do(http.MethodGet, "/api/v1/accounts/"+e.receiverAccount+"/payments/"+paymentID+"/settlement", e.receiverToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	detail := decodeInto[paymentpkg.SettlementDetail](t, raw)
	if len(detail.TaxComponents) != 1 || detail.TaxComponents[0].Amount != 100 || detail.TaxComponents[0].RateBasisPoints != 200 {
		t.Fatalf("tax component breakdown missing: %+v", detail.TaxComponents)
	}
	if detail.TaxReason == "" || !detail.TaxApplicable {
		t.Fatalf("tax applicability must be reported: %+v", detail)
	}

	// payment4: +$100 received, $50 settled, $50 returned. Tax is recorded as a
	// component and never invented as a ledger posting.
	e.assertBalance(t, e.receiverUser, e.receiverAccount, 19000, 0, 19000)
	e.assertBalance(t, e.senderUser, e.senderAccount, 181000, 0, 181000)

	// Deactivate the rule so it cannot leak into any later assertions.
	if _, err := e.db.Exec(ctx, `UPDATE tax_rule_versions SET active=false FROM tax_rules r WHERE tax_rule_versions.tax_rule_id=r.id AND r.rule_key='settlement_tax'`); err != nil {
		t.Fatal(err)
	}
}

// --- 8b. invoice creation, tax snapshot and review -------------------------

func (e *acceptanceEnv) testInvoice(t *testing.T) {
	ctx := context.Background()
	if _, err := e.db.Exec(ctx, `INSERT INTO tax_jurisdictions(code,display_name,currency,enabled) VALUES('INVS','Invoice Jurisdiction','USD',true)`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(ctx, `INSERT INTO tax_rules(jurisdiction_id,rule_key,transaction_type,tax_basis,valid_from)
		SELECT id,'service_tax','service','underlying_service',CURRENT_DATE FROM tax_jurisdictions WHERE code='INVS'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(ctx, `INSERT INTO tax_rule_versions(tax_rule_id,version,rate_basis_points,components,rounding_mode,active,created_by)
		SELECT r.id,1,1800,'[{"code":"CGST","label":"CGST","rate_basis_points":900},{"code":"SGST","label":"SGST","rate_basis_points":900}]'::jsonb,'half_up',true,$1 FROM tax_rules r JOIN tax_jurisdictions j ON j.id=r.jurisdiction_id WHERE j.code='INVS'`, e.senderUser); err != nil {
		t.Fatal(err)
	}

	code, raw := e.do(http.MethodPost, "/api/v1/accounts/"+e.senderAccount+"/invoices", e.senderToken, map[string]any{
		"jurisdiction_code":          "INVS",
		"transaction_type":           "service",
		"recipient_name":             "Acme Recipient",
		"recipient_billing_address":  "1 Test Street",
		"supplier_registered_address": "2 Supplier Avenue",
		"place_of_supply":            "Test Region",
		"items":                      []map[string]any{{"description": "Consulting", "quantity": 1, "unit_amount_cents": 10000, "taxable": true}},
	}, nil)
	e.mustStatus(t, 201, code, raw)
	var created struct {
		ID        string `json:"id"`
		Number    string `json:"invoice_number"`
		Status    string `json:"status"`
		Subtotal  int64  `json:"subtotal_cents"`
		Tax       int64  `json:"tax_cents"`
		Total     int64  `json:"total_cents"`
		Balance   int64  `json:"balance_due_cents"`
		TaxComponents []struct {
			Code   string `json:"code"`
			Amount int64  `json:"amount_cents"`
		} `json:"tax_components"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Number == "" || created.Status != "issued" {
		t.Fatalf("unexpected invoice identity: %+v", created)
	}
	if created.Subtotal != 10000 || created.Tax != 1800 || created.Total != 11800 || created.Balance != 11800 {
		t.Fatalf("unexpected invoice totals: subtotal=%d tax=%d total=%d balance=%d", created.Subtotal, created.Tax, created.Total, created.Balance)
	}
	if len(created.TaxComponents) != 2 {
		t.Fatalf("expected two configured tax components, got %+v", created.TaxComponents)
	}

	// Owner reads the invoice and downloads the PDF document.
	code, raw = e.do(http.MethodGet, "/api/v1/invoices/"+created.ID, e.senderToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	code, raw = e.do(http.MethodGet, "/api/v1/invoices/"+created.ID+"/download", e.senderToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	if !strings.HasPrefix(string(raw), "%PDF") {
		t.Fatalf("expected PDF document, got %q", string(raw[:min(16, len(raw))]))
	}
	// Operations reviews the invoice read-only.
	code, raw = e.do(http.MethodGet, "/api/v1/invoices/"+created.ID, e.opsToken, nil, nil)
	e.mustStatus(t, 200, code, raw)

	// A credit note documents an adjustment without mutating the original.
	code, raw = e.do(http.MethodPost, "/api/v1/invoices/"+created.ID+"/credit-notes", e.senderToken, map[string]any{"amount_cents": 500, "reason": "goodwill credit"}, nil)
	e.mustStatus(t, 201, code, raw)
	code, raw = e.do(http.MethodGet, "/api/v1/invoices/"+created.ID, e.senderToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	var after struct {
		Status string `json:"status"`
		Total  int64  `json:"total_cents"`
	}
	if err := json.Unmarshal(raw, &after); err != nil {
		t.Fatal(err)
	}
	if after.Status != "issued" || after.Total != 11800 {
		t.Fatalf("adjustment mutated the original invoice: %+v", after)
	}

	// The account invoice list includes the issued document.
	code, raw = e.do(http.MethodGet, "/api/v1/accounts/"+e.senderAccount+"/invoices", e.senderToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	if !strings.Contains(string(raw), created.ID) {
		t.Fatalf("invoice list missing %s: %s", created.ID, string(raw))
	}
}

func (e *acceptanceEnv) lookupBeneficiary(ctx context.Context) string {
	var id string
	if err := e.db.QueryRow(ctx, `SELECT id::text FROM beneficiaries WHERE payer_account_id=$1::uuid AND verification_status='ledgerly_account_verified' LIMIT 1`,
		e.senderAccount).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// --- 9. operations read-only -----------------------------------------------

func (e *acceptanceEnv) testOpsReadOnly(t *testing.T) {
	mutations := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, "/api/v1/ops/settlements/" + acceptanceID() + "/action", map[string]string{"action": "approve", "reason": "should be rejected"}},
		{http.MethodPost, "/api/v1/ops/tax-rules", map[string]string{"jurisdiction_code": "ZZ"}},
		{http.MethodPost, "/api/v1/ops/reconciliation/runs", map[string]string{}},
		{http.MethodPost, "/api/v1/ops/reconciliation/cases/" + acceptanceID() + "/resolve", map[string]string{"notes": "should be rejected"}},
		{http.MethodPost, "/api/v1/invoices/" + acceptanceID() + "/credit-notes", map[string]string{"reason": "should be rejected"}},
		{http.MethodPut, "/api/v1/ops/overview", map[string]string{}},
		{http.MethodDelete, "/api/v1/ops/audit", nil},
	}
	for _, m := range mutations {
		code, raw := e.do(m.method, m.path, e.opsToken, m.body, nil)
		if code != 403 {
			t.Fatalf("%s %s: expected 403 for operations mutation, got %d; body=%s", m.method, m.path, code, raw)
		}
		if !strings.Contains(string(raw), "read-only") {
			t.Fatalf("%s %s: expected read-only error message, got %s", m.method, m.path, raw)
		}
	}

	// Owner role cannot reach operations endpoints at all.
	code, raw := e.do(http.MethodGet, "/api/v1/ops/overview", e.senderToken, nil, nil)
	e.mustStatus(t, 403, code, raw)
	code, raw = e.do(http.MethodPost, "/api/v1/ops/tax-rules", e.senderToken, map[string]string{}, nil)
	e.mustStatus(t, 403, code, raw)

	// Operations role cannot reach owner endpoints.
	code, raw = e.do(http.MethodGet, "/api/v1/accounts/"+e.senderAccount+"/payments", e.opsToken, nil, nil)
	e.mustStatus(t, 403, code, raw)
	code, raw = e.do(http.MethodPost, "/api/v1/accounts/"+e.receiverAccount+"/payments/"+e.payment1+"/settlements",
		e.opsToken, map[string]int64{"settlement_amount_cents": 1000}, map[string]string{"Idempotency-Key": "ops-should-fail-01"})
	e.mustStatus(t, 403, code, raw)

	// Owner settlement mutations still reach the settlement service (only the
	// operations role is read-only). payment1 is fully settled, so a fresh
	// preview is a validation conflict rather than a role rejection.
	code, raw = e.do(http.MethodPost, "/api/v1/accounts/"+e.receiverAccount+"/payments/"+e.payment1+"/settlements/preview",
		e.receiverToken, map[string]int64{"settlement_amount_cents": 1000}, nil)
	e.mustStatus(t, 422, code, raw)

	// Read endpoints remain available to operations.
	code, raw = e.do(http.MethodGet, "/api/v1/ops/overview", e.opsToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	code, raw = e.do(http.MethodGet, "/api/v1/ops/settlements", e.opsToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	settlements := decodeInto[struct {
		Settlements         []map[string]any `json:"settlements"`
		ReceiverSettlements []map[string]any `json:"receiver_settlements"`
	}](t, raw)
	if len(settlements.ReceiverSettlements) < 4 {
		t.Fatalf("expected receiver settlements in ops view, got %d", len(settlements.ReceiverSettlements))
	}
	// The legacy settlement review queue remains a distinct record set.
	if len(settlements.Settlements) == 0 {
		t.Fatal("legacy settlement_records queue should still be listed")
	}
	code, raw = e.do(http.MethodGet, "/api/v1/ops/audit", e.opsToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
}

// --- 10. operations user explorer ------------------------------------------

func (e *acceptanceEnv) testOpsExplorer(t *testing.T) {
	var receiverEmail, receiverName, senderNumber, senderAccountID string
	if err := e.db.QueryRow(context.Background(), `SELECT email,full_name FROM users WHERE id=$1::uuid`, e.receiverUser).Scan(&receiverEmail, &receiverName); err != nil {
		t.Fatal(err)
	}
	if err := e.db.QueryRow(context.Background(), `SELECT account_number,id::text FROM accounts WHERE id=$1::uuid`, e.senderAccount).Scan(&senderNumber, &senderAccountID); err != nil {
		t.Fatal(err)
	}

	for _, query := range []string{receiverEmail, receiverName, senderAccountID, senderNumber, e.reference1} {
		code, raw := e.do(http.MethodGet, "/api/v1/ops/users?q="+url.QueryEscape(query), e.opsToken, nil, nil)
		e.mustStatus(t, 200, code, raw)
		found := decodeInto[struct {
			Users []map[string]any `json:"users"`
		}](t, raw)
		var hit bool
		for _, u := range found.Users {
			if normUUID(u["user_id"]) == e.senderUser || normUUID(u["user_id"]) == e.receiverUser {
				hit = true
			}
		}
		if !hit {
			t.Fatalf("search %q returned no expected users: %+v", query, found.Users)
		}
	}

	// Account numbers are masked in explorer output.
	code, raw := e.do(http.MethodGet, "/api/v1/ops/users?q="+url.QueryEscape(senderNumber), e.opsToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	for _, u := range decodeInto[struct {
		Users []map[string]any `json:"users"`
	}](t, raw).Users {
		if number, ok := u["account_number"].(string); ok && strings.Contains(number, senderNumber) {
			t.Fatalf("account number must be masked, got %q", number)
		}
	}

	// User detail with lifetime totals matching the database.
	code, raw = e.do(http.MethodGet, "/api/v1/ops/users/"+e.receiverUser, e.opsToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	detail := decodeInto[struct {
		User       map[string]any   `json:"user"`
		Businesses []map[string]any `json:"businesses"`
		Totals     map[string]int64 `json:"totals"`
	}](t, raw)
	if normUUID(detail.User["user_id"]) != e.receiverUser || len(detail.Businesses) == 0 {
		t.Fatalf("user detail missing identity/business: %+v", detail)
	}
	var expectedIncoming, expectedSettled, expectedReturnedOut int64
	if err := e.db.QueryRow(context.Background(), `
		SELECT COALESCE((SELECT SUM(amount) FROM payments WHERE receiver_account_id=$1::uuid AND status='completed'),0),
			COALESCE((SELECT SUM(settlement_amount) FROM settlements WHERE receiver_account_id=$1::uuid),0),
			COALESCE((SELECT SUM(amount) FROM payment_returns WHERE returning_account_id=$1::uuid),0)`,
		e.receiverAccount).Scan(&expectedIncoming, &expectedSettled, &expectedReturnedOut); err != nil {
		t.Fatal(err)
	}
	if detail.Totals["total_incoming_cents"] != expectedIncoming {
		t.Fatalf("total incoming mismatch: api=%d db=%d", detail.Totals["total_incoming_cents"], expectedIncoming)
	}
	if detail.Totals["total_settled_cents"] != expectedSettled {
		t.Fatalf("total settled mismatch: api=%d db=%d", detail.Totals["total_settled_cents"], expectedSettled)
	}
	if detail.Totals["total_returned_to_senders_cents"] != expectedReturnedOut {
		t.Fatalf("total returned mismatch: api=%d db=%d", detail.Totals["total_returned_to_senders_cents"], expectedReturnedOut)
	}
	if detail.Totals["total_tax_cents"] < 100 {
		t.Fatalf("expected recorded tax total >= 100, got %d", detail.Totals["total_tax_cents"])
	}

	// Accounts summary with masked numbers and live balances.
	code, raw = e.do(http.MethodGet, "/api/v1/ops/users/"+e.receiverUser+"/accounts", e.opsToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	accounts := decodeInto[struct {
		Accounts []map[string]any `json:"accounts"`
	}](t, raw)
	if len(accounts.Accounts) != 1 {
		t.Fatalf("expected one account, got %d", len(accounts.Accounts))
	}
	if number, _ := accounts.Accounts[0]["account_number"].(string); strings.HasPrefix(number, "LDG-") {
		t.Fatalf("explorer account number must be masked: %q", number)
	}
	if ledgerCents, _ := accounts.Accounts[0]["ledger_balance_cents"].(float64); int64(ledgerCents) != 19000 {
		t.Fatalf("unexpected receiver ledger balance in explorer: %v", accounts.Accounts[0]["ledger_balance_cents"])
	}

	// Unified transaction history for the receiver.
	code, raw = e.do(http.MethodGet, "/api/v1/ops/users/"+e.receiverUser+"/transactions", e.opsToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	history := decodeInto[struct {
		Transactions []map[string]any `json:"transactions"`
	}](t, raw)
	seen := map[string]bool{}
	for _, record := range history.Transactions {
		if kind, ok := record["record_type"].(string); ok {
			seen[kind] = true
		}
	}
	for _, want := range []string{"journal", "payment", "settlement", "return"} {
		if !seen[want] {
			t.Fatalf("expected %s records in unified history, got types %v", want, seen)
		}
	}

	// Payment detail with settlement and return records.
	code, raw = e.do(http.MethodGet, "/api/v1/ops/payments/"+e.payment1, e.opsToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	paymentDetail := decodeInto[struct {
		Payment       map[string]any   `json:"payment"`
		Settlements   []map[string]any `json:"settlements"`
		Returns       []map[string]any `json:"returns"`
		Relationships []map[string]any `json:"relationships"`
	}](t, raw)
	if len(paymentDetail.Settlements) != 1 || len(paymentDetail.Returns) != 1 || len(paymentDetail.Relationships) == 0 {
		t.Fatalf("payment detail missing settlement history: %+v", paymentDetail)
	}
	if paymentDetail.Payment["settled_cents"].(float64) != 8000 {
		t.Fatalf("unexpected ops payment settled amount: %+v", paymentDetail.Payment)
	}

	// Transaction detail with entries, relationships and payment event history.
	code, raw = e.do(http.MethodGet, "/api/v1/ops/transactions/"+e.journal1, e.opsToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	tx := decodeInto[struct {
		Transaction   map[string]any   `json:"transaction"`
		Entries       []map[string]any `json:"entries"`
		Related       map[string]any   `json:"related"`
		Relationships []map[string]any `json:"relationships"`
		History       []map[string]any `json:"history"`
	}](t, raw)
	if len(tx.Entries) < 2 {
		t.Fatalf("expected balanced journal entries, got %d", len(tx.Entries))
	}
	if tx.Related["payment"] == nil {
		t.Fatal("related payment missing from transaction detail")
	}
	if len(tx.Relationships) == 0 {
		t.Fatal("transaction relationships missing")
	}
	if len(tx.History) == 0 {
		t.Fatal("payment event history missing from transaction detail")
	}
	debit, credit := tx.Transaction["debit_cents"].(float64), tx.Transaction["credit_cents"].(float64)
	if debit != credit || debit != 10000 {
		t.Fatalf("journal must balance at $100, got debit=%v credit=%v", debit, credit)
	}
}

// --- 11. shared flow visualizations ----------------------------------------

func (e *acceptanceEnv) testFlow(t *testing.T) {
	// Receiver's account flow.
	code, raw := e.do(http.MethodGet, "/api/v1/accounts/"+e.receiverAccount+"/financial-flow", e.receiverToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	graph := decodeInto[flowpkg.Graph](t, raw)
	if !strings.HasSuffix(graph.RootID, e.receiverAccount) || len(graph.Nodes) == 0 || len(graph.Edges) == 0 {
		t.Fatalf("receiver account flow incomplete: root=%q nodes=%d edges=%d", graph.RootID, len(graph.Nodes), len(graph.Edges))
	}
	if graph.Totals.IncomingCents < 28000 {
		t.Fatalf("expected incoming totals to include received payments, got %d", graph.Totals.IncomingCents)
	}
	if graph.Totals.SettledCents < 17000 {
		t.Fatalf("expected settled totals in flow, got %d", graph.Totals.SettledCents)
	}

	// Sender's own account flow.
	code, raw = e.do(http.MethodGet, "/api/v1/accounts/"+e.senderAccount+"/financial-flow", e.senderToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	senderGraph := decodeInto[flowpkg.Graph](t, raw)
	if !strings.HasSuffix(senderGraph.RootID, e.senderAccount) || len(senderGraph.Nodes) == 0 {
		t.Fatalf("sender account flow incomplete: %+v", senderGraph)
	}

	// The sender cannot read the receiver's flow.
	code, raw = e.do(http.MethodGet, "/api/v1/accounts/"+e.receiverAccount+"/financial-flow", e.senderToken, nil, nil)
	e.mustStatus(t, 404, code, raw)

	// Payment flow from both parties.
	code, raw = e.do(http.MethodGet, "/api/v1/accounts/"+e.senderAccount+"/payments/"+e.payment1+"/flow", e.senderToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	paymentFlow := decodeInto[flowpkg.Graph](t, raw)
	if len(paymentFlow.Nodes) == 0 {
		t.Fatal("payment flow has no nodes")
	}
	code, raw = e.do(http.MethodGet, "/api/v1/accounts/"+e.receiverAccount+"/payments/"+e.payment1+"/flow", e.receiverToken, nil, nil)
	e.mustStatus(t, 200, code, raw)

	// Transaction flow.
	code, raw = e.do(http.MethodGet, "/api/v1/accounts/"+e.receiverAccount+"/transactions/"+e.journal1+"/flow", e.receiverToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	if g := decodeInto[flowpkg.Graph](t, raw); len(g.Nodes) == 0 {
		t.Fatal("transaction flow has no nodes")
	}

	// Operations flow endpoints.
	code, raw = e.do(http.MethodGet, "/api/v1/ops/users/"+e.receiverUser+"/financial-flow", e.opsToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	userFlow := decodeInto[flowpkg.Graph](t, raw)
	if !strings.HasSuffix(userFlow.RootID, e.receiverUser) || len(userFlow.Nodes) == 0 {
		t.Fatalf("ops user flow incomplete: %+v", userFlow)
	}
	code, raw = e.do(http.MethodGet, "/api/v1/ops/payments/"+e.payment1+"/flow", e.opsToken, nil, nil)
	e.mustStatus(t, 200, code, raw)
	code, raw = e.do(http.MethodGet, "/api/v1/ops/transactions/"+e.journal1+"/flow", e.opsToken, nil, nil)
	e.mustStatus(t, 200, code, raw)

	// Role separation on flow routes.
	code, raw = e.do(http.MethodGet, "/api/v1/accounts/"+e.senderAccount+"/financial-flow", e.opsToken, nil, nil)
	e.mustStatus(t, 403, code, raw)
	code, raw = e.do(http.MethodGet, "/api/v1/ops/users/"+e.receiverUser+"/financial-flow", e.senderToken, nil, nil)
	e.mustStatus(t, 403, code, raw)
}

// --- 12. authentication ----------------------------------------------------

func (e *acceptanceEnv) testAuthRequired(t *testing.T) {
	paths := []string{
		"/api/v1/accounts/" + e.receiverAccount + "/payments/received",
		"/api/v1/ops/users",
		"/api/v1/ops/overview",
	}
	for _, path := range paths {
		code, raw := e.do(http.MethodGet, path, "", nil, nil)
		if code != 401 {
			t.Fatalf("%s: expected 401 without token, got %d; body=%s", path, code, raw)
		}
	}
	code, _ := e.do(http.MethodGet, "/api/v1/ops/overview", "Bearer not-a-token", nil, nil)
	if code != 401 {
		t.Fatalf("expected 401 for garbage token, got %d", code)
	}
}
