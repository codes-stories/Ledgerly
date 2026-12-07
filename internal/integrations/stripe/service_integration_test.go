package stripe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	stripego "github.com/stripe/stripe-go/v87"
)

type fakeGateway struct {
	intent  *stripego.PaymentIntent
	created int
}

func (g *fakeGateway) CreatePaymentIntent(_ context.Context, params *stripego.PaymentIntentCreateParams) (*stripego.PaymentIntent, error) {
	g.created++
	g.intent = &stripego.PaymentIntent{ID: fmt.Sprintf("pi_test_ledgerly_%d", g.created), Amount: *params.Amount, Currency: stripego.Currency(*params.Currency), ClientSecret: "pi_test_secret", Metadata: params.Metadata}
	return g.intent, nil
}
func (g *fakeGateway) RetrievePaymentIntent(context.Context, string) (*stripego.PaymentIntent, error) {
	return g.intent, nil
}

func TestVerifiedStripeFundingWebhookPostsExactlyOnce(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run Stripe funding integration tests")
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
	schema := "ledgerly_stripe_test_" + stripeTestID()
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
	for _, name := range []string{"000001_init.up.sql", "000002_ledger.up.sql", "000003_user_roles.up.sql", "000004_cards.up.sql", "000005_payments.up.sql", "000006_stripe_funding.up.sql"} {
		sql, err := os.ReadFile("../../../migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	uid, bid, aid := stripeTestID(), stripeTestID(), stripeTestID()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,email,password_hash,full_name) VALUES($1,$2,'unused','Stripe Test')`, uid, uid+"@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO businesses(id,legal_name,display_name) VALUES($1,'Stripe Test LLC','Stripe Test LLC')`, bid); err != nil {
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

	const secret = "whsec_test_stripe_funding"
	gateway := &fakeGateway{}
	svc := &Service{db: db, gateway: gateway, webhookSecret: secret}
	funding, err := svc.CreateFundingIntent(ctx, uid, aid, "stripe-funding-test-001", 50000)
	if err != nil || funding.Status != "pending" || funding.ClientSecret != "pi_test_secret" || funding.StripePaymentID != gateway.intent.ID {
		t.Fatalf("create PaymentIntent failed: result=%+v err=%v", funding, err)
	}
	if _, err := svc.CreateFundingIntent(ctx, uid, aid, "stripe-funding-test-001", 50001); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected changed payload conflict, got %v", err)
	}
	firstPayload, firstSignature := signedSuccessEvent(t, "evt_stripe_success_001", funding.StripePaymentID, funding.ID, aid, 50000, secret)
	if err := svc.ProcessWebhook(ctx, firstPayload, firstSignature); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProcessWebhook(ctx, firstPayload, firstSignature); err != nil {
		t.Fatal(err)
	}
	secondPayload, secondSignature := signedSuccessEvent(t, "evt_stripe_success_002", funding.StripePaymentID, funding.ID, aid, 50000, secret)
	if err := svc.ProcessWebhook(ctx, secondPayload, secondSignature); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProcessWebhook(ctx, firstPayload, "invalid-signature"); !errors.Is(err, ErrSignature) {
		t.Fatalf("expected invalid signature to be rejected, got %v", err)
	}

	var balance, journalCount, debits, credits int64
	if err := db.QueryRow(ctx, `SELECT COALESCE(SUM(CASE WHEN je.direction=la.normal_balance THEN je.amount ELSE -je.amount END),0)::bigint
		FROM ledger_accounts la LEFT JOIN journal_entries je ON je.ledger_account_id=la.id
		LEFT JOIN journal_transactions jt ON jt.id=je.journal_transaction_id AND jt.status='posted'
		WHERE la.account_id=$1::uuid AND (je.id IS NULL OR jt.id IS NOT NULL)`, aid).Scan(&balance); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM journal_transactions WHERE transaction_type='stripe_funding'`).Scan(&journalCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT COALESCE(sum(je.amount) FILTER(WHERE je.direction='debit'),0),COALESCE(sum(je.amount) FILTER(WHERE je.direction='credit'),0)
		FROM journal_entries je JOIN journal_transactions jt ON jt.id=je.journal_transaction_id WHERE jt.transaction_type='stripe_funding'`).Scan(&debits, &credits); err != nil {
		t.Fatal(err)
	}
	if balance != 50000 || journalCount != 1 || debits != 50000 || credits != 50000 {
		t.Fatalf("verified webhook must post one balanced $500 funding: balance=%d journals=%d debit=%d credit=%d", balance, journalCount, debits, credits)
	}

	// Failed payment events mark the funding intent failed without posting a journal.
	failedFunding, err := svc.CreateFundingIntent(ctx, uid, aid, "stripe-funding-test-002", 25000)
	if err != nil || failedFunding.Status != "pending" {
		t.Fatalf("create second funding intent: result=%+v err=%v", failedFunding, err)
	}
	failedPayload, failedSignature := signedFailureEvent(t, "evt_stripe_failed_001", failedFunding.StripePaymentID, failedFunding.ID, aid, 25000, secret)
	if err := svc.ProcessWebhook(ctx, failedPayload, failedSignature); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProcessWebhook(ctx, failedPayload, failedSignature); err != nil {
		t.Fatal(err)
	}
	var failedStatus, failedJournal *string
	if err := db.QueryRow(ctx, `SELECT status, journal_transaction_id::text FROM funding_intents WHERE id=$1::uuid`, failedFunding.ID).Scan(&failedStatus, &failedJournal); err != nil {
		t.Fatal(err)
	}
	if failedStatus == nil || *failedStatus != "failed" || failedJournal != nil {
		t.Fatalf("failed webhook must mark intent failed without a journal: status=%v journal=%v", failedStatus, failedJournal)
	}
	var finalBalance, finalJournals int64
	if err := db.QueryRow(ctx, `SELECT COALESCE(SUM(CASE WHEN je.direction=la.normal_balance THEN je.amount ELSE -je.amount END),0)::bigint
		FROM ledger_accounts la LEFT JOIN journal_entries je ON je.ledger_account_id=la.id
		LEFT JOIN journal_transactions jt ON jt.id=je.journal_transaction_id AND jt.status='posted'
		WHERE la.account_id=$1::uuid AND (je.id IS NULL OR jt.id IS NOT NULL)`, aid).Scan(&finalBalance); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM journal_transactions WHERE transaction_type='stripe_funding'`).Scan(&finalJournals); err != nil {
		t.Fatal(err)
	}
	if finalBalance != 50000 || finalJournals != 1 {
		t.Fatalf("failed event must not move the ledger: balance=%d journals=%d", finalBalance, finalJournals)
	}
}

func stripeTestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	id := hex.EncodeToString(b[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s", id[:8], id[8:12], id[12:16], id[16:20], id[20:])
}
