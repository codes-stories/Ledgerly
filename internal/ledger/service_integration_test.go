package ledger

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
)

func TestFundIsBalancedAndConcurrentRetryPostsOnce(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL ledger integration tests")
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

	schema := "ledgerly_test_" + newTestID()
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

	for _, name := range []string{"000001_init.up.sql", "000002_ledger.up.sql", "000003_user_roles.up.sql"} {
		sql, err := os.ReadFile("../../migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	uid, bid, aid := newTestID(), newTestID(), newTestID()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,email,password_hash,full_name) VALUES($1,$2,'unused','Ledger Test')`, uid, uid+"@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO businesses(id,legal_name,display_name) VALUES($1,'Ledger Test LLC','Ledger Test LLC')`, bid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO business_members(business_id,user_id,role) VALUES($1,$2,'owner')`, bid, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO accounts(id,business_id,account_number) VALUES($1,$2,$3)`, aid, bid, "TST-"+strings.ReplaceAll(aid, "-", "")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO ledger_accounts(account_id,code,name,account_type,normal_balance) VALUES($1,$2,'Customer funds','liability','credit')`, aid, "CUST-"+strings.ReplaceAll(aid, "-", "")); err != nil {
		t.Fatal(err)
	}

	svc := New(db)
	key := "concurrent-fund-" + newTestID()
	start := make(chan struct{})
	results := make(chan FundResult, 2)
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			result, err := svc.Fund(ctx, uid, aid, key, 50000)
			if err != nil {
				errs <- err
				return
			}
			results <- result
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	created, duplicate := 0, 0
	journalID := ""
	for result := range results {
		if result.Duplicate {
			duplicate++
		} else {
			created++
		}
		if journalID == "" {
			journalID = result.JournalTransactionID
		} else if journalID != result.JournalTransactionID {
			t.Fatalf("idempotent requests returned different journals: %s != %s", journalID, result.JournalTransactionID)
		}
	}
	if created != 1 || duplicate != 1 {
		t.Fatalf("expected exactly one posting and one duplicate, got created=%d duplicate=%d", created, duplicate)
	}

	balance, err := svc.Balance(ctx, uid, aid)
	if err != nil {
		t.Fatal(err)
	}
	if balance.LedgerBalance != 50000 || balance.AvailableBalance != 50000 {
		t.Fatalf("unexpected balance: %+v", balance)
	}
	transaction, err := svc.Transaction(ctx, uid, aid, journalID)
	if err != nil {
		t.Fatalf("load posted transaction details: %v", err)
	}
	if transaction.ID != journalID || transaction.Amount != 50000 || transaction.Direction != "credit" {
		t.Fatalf("unexpected transaction detail: %+v", transaction)
	}
	if _, err := svc.Transaction(ctx, newTestID(), aid, journalID); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("expected ownership check to hide transaction, got %v", err)
	}
	var journalCount, debit, credit int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM journal_transactions WHERE id=$1`, journalID).Scan(&journalCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT COALESCE(sum(amount) FILTER(WHERE direction='debit'),0), COALESCE(sum(amount) FILTER(WHERE direction='credit'),0) FROM journal_entries WHERE journal_transaction_id=$1`, journalID).Scan(&debit, &credit); err != nil {
		t.Fatal(err)
	}
	if journalCount != 1 || debit != 50000 || credit != 50000 {
		t.Fatalf("expected one balanced $500 journal, count=%d debit=%d credit=%d", journalCount, debit, credit)
	}
	if _, err := db.Exec(ctx, `UPDATE journal_entries SET amount=1 WHERE journal_transaction_id=$1`, journalID); err == nil {
		t.Fatal("expected posted journal entry update to be rejected")
	}
	if _, err := db.Exec(ctx, `DELETE FROM journal_entries WHERE journal_transaction_id=$1`, journalID); err == nil {
		t.Fatal("expected posted journal entry deletion to be rejected")
	}
	if _, err := svc.Fund(ctx, uid, aid, key, 50001); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("expected changed request to conflict, got %v", err)
	}
}

func newTestID() string {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(data[:])
}
