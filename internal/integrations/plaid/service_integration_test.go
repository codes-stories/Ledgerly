package plaid

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

type fakePlaidProvider struct {
	pages     []SyncPage
	seenToken string
}

func (p *fakePlaidProvider) CreateLinkToken(context.Context, string, string) (string, error) {
	return "link-sandbox-token", nil
}
func (p *fakePlaidProvider) ExchangePublicToken(context.Context, string) (ExchangeResult, error) {
	return ExchangeResult{ItemID: "item_test_ledgerly", AccessToken: "access-token-test-only", Accounts: []BankAccount{{ProviderID: "plaid-account-1", Name: "Checking", Official: "Northstar Checking", Mask: "4412", Type: "depository", Subtype: "checking", Currency: "USD"}}}, nil
}
func (p *fakePlaidProvider) SyncTransactions(_ context.Context, token, cursor string) (SyncPage, error) {
	p.seenToken = token
	if len(p.pages) == 0 {
		return SyncPage{}, nil
	}
	page := p.pages[0]
	p.pages = p.pages[1:]
	return page, nil
}

func TestPlaidSyncStoresExternalTransactionsAndEncryptsToken(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run Plaid integration tests")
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
	schema := "ledgerly_plaid_test_" + plaidTestID()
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
	for _, name := range []string{"000001_init.up.sql", "000002_ledger.up.sql", "000003_user_roles.up.sql", "000004_cards.up.sql", "000005_payments.up.sql", "000006_stripe_funding.up.sql", "000007_plaid.up.sql"} {
		sql, err := os.ReadFile("../../../migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	userID, businessID, accountID := plaidTestID(), plaidTestID(), plaidTestID()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,email,password_hash,full_name) VALUES($1,$2,'unused','Plaid Test')`, userID, userID+"@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO businesses(id,legal_name,display_name) VALUES($1,'Plaid Test LLC','Plaid Test LLC')`, businessID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO business_members(business_id,user_id,role) VALUES($1,$2,'owner')`, businessID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO accounts(id,business_id,account_number) VALUES($1,$2,$3)`, accountID, businessID, "TST-"+accountID); err != nil {
		t.Fatal(err)
	}
	key := []byte("0123456789abcdef0123456789abcdef")
	provider := &fakePlaidProvider{pages: []SyncPage{
		{Added: []BankTransaction{{ProviderID: "tx-1", AccountID: "plaid-account-1", Amount: decimal.RequireFromString("12.34"), Currency: "USD", Name: "Hardware Store", Merchant: "Hardware Store", Date: "2026-12-01"}, {ProviderID: "tx-2", AccountID: "plaid-account-1", Amount: decimal.RequireFromString("4.50"), Currency: "USD", Name: "Coffee Shop", Date: "2026-12-02"}}, Next: "cursor-1", HasMore: true},
		{Modified: []BankTransaction{{ProviderID: "tx-1", AccountID: "plaid-account-1", Amount: decimal.RequireFromString("11.99"), Currency: "USD", Name: "Hardware Store Updated", Merchant: "Hardware Store", Date: "2026-12-01"}}, Removed: []RemovedTransaction{{ProviderID: "tx-2", AccountID: "plaid-account-1"}}, Next: "cursor-2"},
	}}
	svc := NewWithProvider(db, provider, key, "")
	linkToken, err := svc.LinkToken(ctx, userID, accountID)
	if err != nil || linkToken != "link-sandbox-token" {
		t.Fatalf("Link token failed: %q %v", linkToken, err)
	}
	item, err := svc.Exchange(ctx, userID, accountID, "public-sandbox-token")
	if err != nil || item.ItemID != "item_test_ledgerly" || len(item.Accounts) != 1 {
		t.Fatalf("exchange failed: %+v %v", item, err)
	}
	var encrypted, nonce []byte
	if err := db.QueryRow(ctx, `SELECT encrypted_access_token,token_nonce FROM plaid_items WHERE id=$1`, item.ID).Scan(&encrypted, &nonce); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encrypted), "access-token-test-only") || len(nonce) == 0 {
		t.Fatal("Plaid access token was not encrypted at rest")
	}
	synced, err := svc.Sync(ctx, userID, accountID, item.ItemID)
	if err != nil || synced.Added != 2 || synced.Modified != 1 || synced.Removed != 1 || synced.Cursor != "cursor-2" {
		t.Fatalf("sync result=%+v err=%v", synced, err)
	}
	var storedCursor string
	if err := db.QueryRow(ctx, `SELECT transactions_cursor FROM plaid_items WHERE provider_item_id=$1`, item.ItemID).Scan(&storedCursor); err != nil {
		t.Fatal(err)
	}
	if storedCursor != "cursor-2" {
		t.Fatalf("stored cursor = %q, want cursor-2", storedCursor)
	}
	if provider.seenToken != "access-token-test-only" {
		t.Fatal("decrypted access token was not passed to provider")
	}
	var amount int64
	if err := db.QueryRow(ctx, `SELECT amount FROM external_transactions WHERE provider_transaction_id='tx-1'`).Scan(&amount); err != nil {
		t.Fatal(err)
	}
	if amount != 1199 {
		t.Fatalf("modified transaction amount = %d cents, want 1199", amount)
	}
	var removed string
	if err := db.QueryRow(ctx, `SELECT status FROM external_transactions WHERE provider_transaction_id='tx-2'`).Scan(&removed); err != nil {
		t.Fatal(err)
	}
	if removed != "removed" {
		t.Fatalf("removed transaction status=%s", removed)
	}
	list, err := svc.ListExternalTransactions(ctx, userID, accountID)
	if err != nil || len(list) != 1 || list[0].Amount != 1199 {
		t.Fatalf("external transaction list=%+v err=%v", list, err)
	}
}

func plaidTestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	value := hex.EncodeToString(b[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s", value[:8], value[8:12], value[12:16], value[16:20], value[20:])
}
