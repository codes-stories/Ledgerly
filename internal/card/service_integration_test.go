package card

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
	"github.com/your-github-username/ledgerly/internal/ledger"
)

func TestAuthorizationPartialSettlementAndReversal(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL card lifecycle integration tests")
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
	schema := "ledgerly_card_test_" + cardTestID()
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
	uid, bid, aid := cardTestID(), cardTestID(), cardTestID()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,email,password_hash,full_name) VALUES($1,$2,'unused','Card Test')`, uid, uid+"@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO businesses(id,legal_name,display_name) VALUES($1,'Card Test LLC','Card Test LLC')`, bid); err != nil {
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
	if _, err := ledgerSvc.Fund(ctx, uid, aid, "card-test-funding-001", 50000); err != nil {
		t.Fatal(err)
	}
	svc := New(db)
	issued, err := svc.CreateCard(ctx, uid, aid)
	if err != nil {
		t.Fatal(err)
	}
	authorized, err := svc.Authorize(ctx, uid, aid, issued.ID, "auth-event-0001", "Northstar Market", 8000)
	if err != nil || authorized.Status != "authorized" || authorized.ActiveHold != 8000 {
		t.Fatalf("authorization failed: result=%+v err=%v", authorized, err)
	}
	checkBalance(t, ctx, ledgerSvc, uid, aid, 50000, 8000, 42000)

	settlementResults := make(chan CardTransaction, 2)
	settlementErrors := make(chan error, 2)
	startSettlement := make(chan struct{})
	var settlementWG sync.WaitGroup
	for range 2 {
		settlementWG.Add(1)
		go func() {
			defer settlementWG.Done()
			<-startSettlement
			result, err := svc.Settle(ctx, uid, aid, authorized.ID, "settlement-event-0001", 6500)
			if err != nil {
				settlementErrors <- err
				return
			}
			settlementResults <- result
		}()
	}
	close(startSettlement)
	settlementWG.Wait()
	close(settlementResults)
	close(settlementErrors)
	for err := range settlementErrors {
		t.Fatal(err)
	}
	createdSettlement, replayedSettlement := 0, 0
	for result := range settlementResults {
		if result.Status != "settled" || result.SettledAmount != 6500 || result.SettlementJournal == "" {
			t.Fatalf("unexpected concurrent settlement result: %+v", result)
		}
		if result.Duplicate {
			replayedSettlement++
		} else {
			createdSettlement++
		}
	}
	if createdSettlement != 1 || replayedSettlement != 1 {
		t.Fatalf("expected one settlement and one replay, got created=%d replayed=%d", createdSettlement, replayedSettlement)
	}
	checkBalance(t, ctx, ledgerSvc, uid, aid, 43500, 0, 43500)
	var settlementCount, settlementDebits int64
	if err := db.QueryRow(ctx, `SELECT count(DISTINCT jt.id),COALESCE(sum(je.amount) FILTER(WHERE je.direction='debit'),0)
		FROM card_transactions ct JOIN journal_transactions jt ON jt.id=ct.settlement_journal_transaction_id
		JOIN journal_entries je ON je.journal_transaction_id=jt.id WHERE ct.id=$1`, authorized.ID).Scan(&settlementCount, &settlementDebits); err != nil {
		t.Fatal(err)
	}
	if settlementCount != 1 || settlementDebits != 6500 {
		t.Fatalf("expected exactly one $65 settlement debit, got count=%d amount=%d", settlementCount, settlementDebits)
	}

	reversed, err := svc.Reverse(ctx, uid, aid, authorized.ID, "reversal-event-0001")
	if err != nil || reversed.Status != "reversed" || reversed.ReversalJournal == "" {
		t.Fatalf("reversal failed: result=%+v err=%v", reversed, err)
	}
	checkBalance(t, ctx, ledgerSvc, uid, aid, 50000, 0, 50000)
	if _, err := svc.Reverse(ctx, uid, aid, authorized.ID, "reversal-event-0002"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected repeated reversal with a new event to be rejected, got %v", err)
	}

	// An uncaptured authorization can be cancelled; the full hold is released without a journal.
	cancelledAuth, err := svc.Authorize(ctx, uid, aid, issued.ID, "authorization-event-0002", "Hotel Northstar", 9000)
	if err != nil || cancelledAuth.Status != "authorized" {
		t.Fatalf("second authorization failed: result=%+v err=%v", cancelledAuth, err)
	}
	checkBalance(t, ctx, ledgerSvc, uid, aid, 50000, 9000, 41000)
	cancelled, err := svc.Cancel(ctx, uid, aid, cancelledAuth.ID, "cancellation-event-0001")
	if err != nil || cancelled.Status != "cancelled" || cancelled.ActiveHold != 0 {
		t.Fatalf("authorization cancellation failed: result=%+v err=%v", cancelled, err)
	}
	cancelledAgain, err := svc.Cancel(ctx, uid, aid, cancelledAuth.ID, "cancellation-event-0001")
	if err != nil || !cancelledAgain.Duplicate || cancelledAgain.Status != "cancelled" {
		t.Fatalf("duplicate cancellation was not idempotent: result=%+v err=%v", cancelledAgain, err)
	}
	checkBalance(t, ctx, ledgerSvc, uid, aid, 50000, 0, 50000)
	if _, err := svc.Settle(ctx, uid, aid, cancelledAuth.ID, "late-settlement-0001", 9000); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected cancelled authorization settlement to be rejected, got %v", err)
	}
}

func checkBalance(t *testing.T, ctx context.Context, svc *ledger.Service, user, account string, ledgerCents, holdsCents, availableCents int64) {
	t.Helper()
	balance, err := svc.Balance(ctx, user, account)
	if err != nil {
		t.Fatal(err)
	}
	if balance.LedgerBalance != ledgerCents || balance.ActiveHolds != holdsCents || balance.AvailableBalance != availableCents {
		t.Fatalf("expected ledger=%d holds=%d available=%d; got %+v", ledgerCents, holdsCents, availableCents, balance)
	}
}

func cardTestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return strings.ToLower(hex.EncodeToString(b[:]))
}
