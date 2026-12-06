package payment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	beneficiarypkg "github.com/your-github-username/ledgerly/internal/beneficiary"
	"github.com/your-github-username/ledgerly/internal/ledger"
)

func TestOutboundPaymentReserveCompleteReturn(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL payment integration tests")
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
	schema := "ledgerly_payment_test_" + paymentTestID()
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
	for _, name := range []string{"000001_init.up.sql", "000002_ledger.up.sql", "000003_user_roles.up.sql", "000004_cards.up.sql", "000005_payments.up.sql", "000006_stripe_funding.up.sql", "000007_plaid.up.sql", "000008_operations.up.sql", "000009_lifecycle_failures.up.sql", "000010_recipient_settlement_invoice.up.sql", "000011_receiver_settlement.up.sql"} {
		sql, err := os.ReadFile("../../migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	uid, bid, aid := paymentTestID(), paymentTestID(), paymentTestID()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,email,password_hash,full_name) VALUES($1,$2,'unused','Payment Test')`, uid, uid+"@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO businesses(id,legal_name,display_name) VALUES($1,'Payment Test LLC','Payment Test LLC')`, bid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO business_members(business_id,user_id,role) VALUES($1,$2,'owner')`, bid, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO accounts(id,business_id,account_number) VALUES($1,$2,$3)`, aid, bid, "TST-"+aid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO ledger_accounts(account_id,code,name,account_type,normal_balance) VALUES($1,$2,'Customer funds','liability','credit')`, aid, "CUST-"+aid); err != nil {
		t.Fatal(err)
	}
	ledgerSvc := ledger.New(db)
	if _, err := ledgerSvc.Fund(ctx, uid, aid, "payment-test-funding-001", 50000); err != nil {
		t.Fatal(err)
	}
	svc := New(db, SimulatedProvider{})
	created, err := svc.Create(ctx, uid, aid, "payment-test-create-001", "Harbor Supply LLC", "•••• 4412", 10000)
	if err != nil || created.Status != "pending" || created.ActiveHold != 10000 || !strings.HasPrefix(created.ProviderReference, "SIM-") {
		t.Fatalf("create payment failed: result=%+v err=%v", created, err)
	}
	checkPaymentBalance(t, ctx, ledgerSvc, uid, aid, 50000, 10000, 40000)
	duplicate, err := svc.Create(ctx, uid, aid, "payment-test-create-001", "Harbor Supply LLC", "•••• 4412", 10000)
	if err != nil || !duplicate.Duplicate || duplicate.ID != created.ID {
		t.Fatalf("duplicate request created another payment: result=%+v err=%v", duplicate, err)
	}
	if _, err := svc.Create(ctx, uid, aid, "payment-test-create-001", "Harbor Supply LLC", "•••• 4412", 10001); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected idempotency conflict, got %v", err)
	}
	if _, err := svc.Create(ctx, uid, aid, "payment-test-insufficient-001", "Other Vendor", "•••• 1111", 50000); !errors.Is(err, ErrInsufficient) {
		t.Fatalf("expected insufficient funds, got %v", err)
	}
	completionResults := make(chan Payment, 2)
	completionErrors := make(chan error, 2)
	startCompletion := make(chan struct{})
	var completionWG sync.WaitGroup
	for range 2 {
		completionWG.Add(1)
		go func() {
			defer completionWG.Done()
			<-startCompletion
			result, err := svc.Complete(ctx, uid, aid, created.ID, "provider-complete-0001")
			if err != nil {
				completionErrors <- err
				return
			}
			completionResults <- result
		}()
	}
	close(startCompletion)
	completionWG.Wait()
	close(completionResults)
	close(completionErrors)
	for err := range completionErrors {
		t.Fatal(err)
	}
	var completed Payment
	createdCompletion, replayedCompletion := 0, 0
	for result := range completionResults {
		if result.Status != "completed" || result.JournalTransaction == "" {
			t.Fatalf("unexpected concurrent completion result: %+v", result)
		}
		completed = result
		if result.Duplicate {
			replayedCompletion++
		} else {
			createdCompletion++
		}
	}
	if createdCompletion != 1 || replayedCompletion != 1 {
		t.Fatalf("expected one completion and one replay, got created=%d replayed=%d", createdCompletion, replayedCompletion)
	}
	checkPaymentBalance(t, ctx, ledgerSvc, uid, aid, 40000, 0, 40000)
	returned, err := svc.Return(ctx, uid, aid, created.ID, "provider-return-0001")
	if err != nil || returned.Status != "returned" || returned.ReturnJournal == "" {
		t.Fatalf("return payment failed: result=%+v err=%v", returned, err)
	}
	returnedAgain, err := svc.Return(ctx, uid, aid, created.ID, "provider-return-0001")
	if err != nil || !returnedAgain.Duplicate {
		t.Fatalf("duplicate return was not idempotent: result=%+v err=%v", returnedAgain, err)
	}
	checkPaymentBalance(t, ctx, ledgerSvc, uid, aid, 50000, 0, 50000)
	var outboundDebits, returnCredits int64
	if err := db.QueryRow(ctx, `SELECT COALESCE(sum(je.amount) FILTER(WHERE je.direction='debit'),0) FROM journal_entries je WHERE je.journal_transaction_id=$1`, completed.JournalTransaction).Scan(&outboundDebits); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT COALESCE(sum(je.amount) FILTER(WHERE je.direction='credit'),0) FROM journal_entries je WHERE je.journal_transaction_id=$1`, returned.ReturnJournal).Scan(&returnCredits); err != nil {
		t.Fatal(err)
	}
	if outboundDebits != 10000 || returnCredits != 10000 {
		t.Fatalf("expected one $100 debit and one $100 return credit, got %d and %d", outboundDebits, returnCredits)
	}

	failedPayment, err := svc.Create(ctx, uid, aid, "payment-test-failed-create-001", "Failed Vendor", "•••• 9922", 2500)
	if err != nil || failedPayment.Status != "pending" {
		t.Fatalf("create payment for failure path: result=%+v err=%v", failedPayment, err)
	}
	checkPaymentBalance(t, ctx, ledgerSvc, uid, aid, 50000, 2500, 47500)
	failed, err := svc.Fail(ctx, uid, aid, failedPayment.ID, "provider-failed-event-001")
	if err != nil || failed.Status != "failed" || failed.ActiveHold != 0 || failed.JournalTransaction != "" {
		t.Fatalf("fail payment should release reservation without posting: result=%+v err=%v", failed, err)
	}
	failedAgain, err := svc.Fail(ctx, uid, aid, failedPayment.ID, "provider-failed-event-001")
	if err != nil || !failedAgain.Duplicate || failedAgain.Status != "failed" {
		t.Fatalf("duplicate failure event was not idempotent: result=%+v err=%v", failedAgain, err)
	}
	if _, err := svc.Complete(ctx, uid, aid, failedPayment.ID, "provider-complete-after-failure"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected completed transition after failure to be rejected, got %v", err)
	}
	checkPaymentBalance(t, ctx, ledgerSvc, uid, aid, 50000, 0, 50000)

	var beneficiaryID string
	if err := db.QueryRow(ctx, `INSERT INTO beneficiaries(payer_account_id,beneficiary_type,display_name,destination_fingerprint,destination_mask,verification_status)
		VALUES($1,'external','Harbor Invoice Recipient','fake-fingerprint','•••• 4412','customer_attested') RETURNING id::text`, aid).Scan(&beneficiaryID); err != nil {
		t.Fatal(err)
	}
	preview, err := svc.PreviewPayment(ctx, uid, aid, beneficiaryID, "Invoice INV-1002 supplier payment", "INV-1002", 1200)
	if err != nil || preview.ConfirmationID == "" || preview.Total != 1200 || preview.Tax != 0 || preview.VerificationStatus != "customer_attested" {
		t.Fatalf("payment preview failed: result=%+v err=%v", preview, err)
	}
	confirmed, err := svc.ConfirmPayment(ctx, uid, aid, preview.ConfirmationID)
	if err != nil || confirmed.Status != "pending" || confirmed.Purpose != "Invoice INV-1002 supplier payment" || confirmed.InvoiceReference != "INV-1002" || confirmed.ActiveHold != 1200 {
		t.Fatalf("confirmed payment is incorrect: result=%+v err=%v", confirmed, err)
	}
	confirmedAgain, err := svc.ConfirmPayment(ctx, uid, aid, preview.ConfirmationID)
	if err != nil || !confirmedAgain.Duplicate || confirmedAgain.ID != confirmed.ID {
		t.Fatalf("duplicate confirmation did not return the same payment: result=%+v err=%v", confirmedAgain, err)
	}
	checkPaymentBalance(t, ctx, ledgerSvc, uid, aid, 50000, 1200, 48800)

	var unverifiedBeneficiaryID string
	if err := db.QueryRow(ctx, `INSERT INTO beneficiaries(payer_account_id,beneficiary_type,display_name,destination_fingerprint,destination_mask,verification_status)
		VALUES($1,'external','Not Verified Recipient','unverified-fingerprint','•••• 1111','external_unverified') RETURNING id::text`, aid).Scan(&unverifiedBeneficiaryID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PreviewPayment(ctx, uid, aid, unverifiedBeneficiaryID, "Unverified test", "", 100); !errors.Is(err, ErrBeneficiaryUnverified) {
		t.Fatalf("expected unverified external beneficiary to be rejected, got %v", err)
	}

	internalRecipientUser, internalRecipientBusiness, internalRecipientAccount := paymentTestID(), paymentTestID(), paymentTestID()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,email,password_hash,full_name) VALUES($1,'recipient@example.test','unused','Recipient Owner')`, internalRecipientUser); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO businesses(id,legal_name,display_name) VALUES($1,'Recipient LLC','Recipient LLC')`, internalRecipientBusiness); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO business_members(business_id,user_id,role) VALUES($1,$2,'owner')`, internalRecipientBusiness, internalRecipientUser); err != nil {
		t.Fatal(err)
	}
	internalAccountNumber := "LDG-" + strings.ToUpper(strings.ReplaceAll(internalRecipientUser, "-", "")[:12])
	if _, err := db.Exec(ctx, `INSERT INTO accounts(id,business_id,account_number) VALUES($1,$2,$3)`, internalRecipientAccount, internalRecipientBusiness, internalAccountNumber); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO ledger_accounts(account_id,code,name,account_type,normal_balance) VALUES($1,$2,'Recipient funds','liability','credit')`, internalRecipientAccount, "CUST-"+internalRecipientAccount); err != nil {
		t.Fatal(err)
	}
	beneficiaryService := beneficiarypkg.New(db)
	internalBeneficiary, err := beneficiaryService.Verify(ctx, uid, aid, beneficiarypkg.VerifyInput{Email: "recipient@example.test", Name: "Recipient Owner", Destination: internalAccountNumber})
	if err != nil || internalBeneficiary.VerificationStatus != "ledgerly_account_verified" || internalBeneficiary.DestinationMask != "•••• "+internalAccountNumber[len(internalAccountNumber)-4:] {
		t.Fatalf("internal Ledgerly recipient did not match safely: result=%+v err=%v", internalBeneficiary, err)
	}
	if _, err := beneficiaryService.Verify(ctx, uid, aid, beneficiarypkg.VerifyInput{Email: "recipient@example.test", Name: "Recipient Owner", Destination: "LDG-MISMATCH123"}); err == nil {
		t.Fatal("expected a recipient with mismatched account identifier to remain unverified")
	}
	if _, err := beneficiaryService.Get(ctx, paymentTestID(), aid, internalBeneficiary.ID); !errors.Is(err, beneficiarypkg.ErrNotFound) {
		t.Fatalf("expected beneficiary access to enforce payer ownership, got %v", err)
	}
}

func checkPaymentBalance(t *testing.T, ctx context.Context, svc *ledger.Service, user, account string, ledgerCents, holdsCents, availableCents int64) {
	t.Helper()
	b, err := svc.Balance(ctx, user, account)
	if err != nil {
		t.Fatal(err)
	}
	if b.LedgerBalance != ledgerCents || b.ActiveHolds != holdsCents || b.AvailableBalance != availableCents {
		t.Fatalf("expected ledger=%d holds=%d available=%d; got %+v", ledgerCents, holdsCents, availableCents, b)
	}
}

func paymentTestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
