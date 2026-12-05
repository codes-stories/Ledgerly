package payment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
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
	for _, name := range []string{"000001_init.up.sql", "000002_ledger.up.sql", "000003_user_roles.up.sql", "000004_cards.up.sql", "000005_payments.up.sql"} {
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
	completed, err := svc.Complete(ctx, uid, aid, created.ID, "provider-complete-0001")
	if err != nil || completed.Status != "completed" || completed.JournalTransaction == "" {
		t.Fatalf("complete payment failed: result=%+v err=%v", completed, err)
	}
	completedAgain, err := svc.Complete(ctx, uid, aid, created.ID, "provider-complete-0001")
	if err != nil || !completedAgain.Duplicate {
		t.Fatalf("duplicate completion was not idempotent: result=%+v err=%v", completedAgain, err)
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
