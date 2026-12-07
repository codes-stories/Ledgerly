package operations

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	authmw "github.com/codes-stories/ledgerly/internal/middleware"
	tokenpkg "github.com/codes-stories/ledgerly/internal/token"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestReconciliationFindsExactNearDuplicateStatusAndMissingExternal(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL reconciliation integration tests")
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
	schema := "ledgerly_ops_test_" + operationsTestID()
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
		for _, name := range []string{"000001_init.up.sql", "000002_ledger.up.sql", "000003_user_roles.up.sql", "000004_cards.up.sql", "000005_payments.up.sql", "000006_stripe_funding.up.sql", "000007_plaid.up.sql", "000008_operations.up.sql", "000009_lifecycle_failures.up.sql", "000010_recipient_settlement_invoice.up.sql", "000011_receiver_settlement.up.sql", "000012_reconciliation_classification.up.sql"} {
		sql, err := os.ReadFile("../../migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	var opsID string
	if err := db.QueryRow(ctx, `SELECT id::text FROM users WHERE email='ops@ledgerly.test'`).Scan(&opsID); err != nil {
		t.Fatal(err)
	}
	ownerID, businessID, accountID, itemID, bankAccountID := operationsTestID(), operationsTestID(), operationsTestID(), operationsTestID(), operationsTestID()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,email,password_hash,full_name) VALUES($1,$2,'unused','Ops Test Owner')`, ownerID, ownerID+"@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO businesses(id,legal_name,display_name) VALUES($1,'Ops Test LLC','Ops Test LLC')`, businessID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO business_members(business_id,user_id,role) VALUES($1,$2,'owner')`, businessID, ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO accounts(id,business_id,account_number) VALUES($1,$2,$3)`, accountID, businessID, "OPS-"+accountID); err != nil {
		t.Fatal(err)
	}
	var liabilityID, cashID string
	if err := db.QueryRow(ctx, `INSERT INTO ledger_accounts(account_id,code,name,account_type,normal_balance) VALUES($1,$2,'Customer funds','liability','credit') RETURNING id::text`, accountID, "CUST-"+accountID).Scan(&liabilityID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT id::text FROM ledger_accounts WHERE code='SYS_BANK_CASH_USD'`).Scan(&cashID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO plaid_items(id,account_id,provider_item_id,encrypted_access_token,token_nonce) VALUES($1,$2,$3,'x','x')`, itemID, accountID, "item-"+itemID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO external_bank_accounts(id,plaid_item_id,provider_account_id,name,account_type,currency) VALUES($1,$2,$3,'Sandbox checking','depository','USD')`, bankAccountID, itemID, "bank-"+bankAccountID); err != nil {
		t.Fatal(err)
	}
	day, tomorrow := time.Now().UTC().Format("2006-01-02"), time.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02")
	createJournal := func(reference string, cents int64) {
		t.Helper()
		var journalID string
		if err := db.QueryRow(ctx, `INSERT INTO journal_transactions(reference,transaction_type,description,status,created_at) VALUES($1,'card_settlement','Ops test card purchase','draft',$2::date::timestamptz) RETURNING id::text`, reference, day).Scan(&journalID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, `INSERT INTO journal_entries(journal_transaction_id,ledger_account_id,direction,amount,currency) VALUES($1,$2,'debit',$3,'USD'),($1,$4,'credit',$3,'USD')`, journalID, liabilityID, cents, cashID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, `UPDATE journal_transactions SET status='posted' WHERE id=$1`, journalID); err != nil {
			t.Fatal(err)
		}
	}
	createJournal("OPS-EXACT-"+accountID, 6500)
	createJournal("OPS-MISSING-"+accountID, 1234)
	createJournal("OPS-DUP-A-"+accountID, 8888)
	createJournal("OPS-DUP-B-"+accountID, 8888)
	insertExternal := func(providerID string, cents int64, date string, pending bool, status string) {
		t.Helper()
		if _, err := db.Exec(ctx, `INSERT INTO external_transactions(external_bank_account_id,provider_transaction_id,amount,currency,name,transaction_date,is_pending,status) VALUES($1,$2,$3,'USD','Test merchant',$4::date,$5,$6)`, bankAccountID, providerID, cents, date, pending, status); err != nil {
			t.Fatal(err)
		}
	}
	insertExternal("external-exact", 6500, day, false, "posted")
	insertExternal("external-status", 6500, day, true, "pending")
	insertExternal("external-near", 6499, tomorrow, false, "posted")
	insertExternal("external-date", 6500, tomorrow, false, "posted")
	insertExternal("external-dupe-a", 7777, day, false, "posted")
	insertExternal("external-dupe-b", 7777, day, false, "posted")

	secret := "operations-test-secret-that-is-at-least-32-bytes"
	jwt, err := tokenpkg.IssueToken(opsID, "ops", secret, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	r.Route("/api/v1", func(api chi.Router) {
		api.Group(func(ops chi.Router) {
			ops.Use(authmw.Auth(secret), authmw.RequireRole("ops"))
			ops.Route("/ops", New(db, DefaultTolerance).Routes)
		})
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ops/reconciliation/runs", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+jwt)
	response := httptest.NewRecorder()
	r.ServeHTTP(response, req)
	if response.Code != http.StatusCreated {
		t.Fatalf("reconciliation run: status=%d body=%s", response.Code, response.Body.String())
	}
	var result struct {
		RunID    string         `json:"run_id"`
		Findings int            `json:"findings"`
		Summary  map[string]any `json:"summary"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Findings < 8 {
		t.Fatalf("expected status, near, date, duplicates and missing records; got %d findings", result.Findings)
	}
	matched, ok := result.Summary["matched"].(float64)
	if !ok || matched < 1 {
		t.Fatalf("expected at least one matched external transaction, summary=%v", result.Summary)
	}
	var classified []string
	rows, err := db.Query(ctx, `SELECT DISTINCT discrepancy_type FROM reconciliation_cases WHERE run_id=$1::uuid`, result.RunID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var classification string
		if err := rows.Scan(&classification); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		classified = append(classified, classification)
	}
	rows.Close()
	joined := "," + strings.Join(classified, ",") + ","
	for _, expected := range []string{"status_mismatch", "amount_mismatch", "date_mismatch", "duplicate_external", "duplicate_internal", "missing_external"} {
		if !strings.Contains(joined, ","+expected+",") {
			t.Fatalf("missing %s in reconciliation classifications %v", expected, classified)
		}
	}
	if strings.Contains(joined, ",missing_internal,") {
		t.Fatalf("unexpected missing_internal classification %v", classified)
	}
	var nearSummary string
	if err := db.QueryRow(ctx, `SELECT summary FROM reconciliation_cases WHERE run_id=$1::uuid AND discrepancy_type='amount_mismatch' LIMIT 1`, result.RunID).Scan(&nearSummary); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(nearSummary, "6499") || !strings.Contains(nearSummary, "6500") || !strings.Contains(nearSummary, "at most 1 cent(s)") || !strings.Contains(nearSummary, "at most 1 day(s)") {
		t.Fatalf("near match summary lacks comparison evidence: %s", nearSummary)
	}
	var dateSummary string
	if err := db.QueryRow(ctx, `SELECT summary FROM reconciliation_cases WHERE run_id=$1::uuid AND discrepancy_type='date_mismatch' LIMIT 1`, result.RunID).Scan(&dateSummary); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dateSummary, "Amounts match exactly") {
		t.Fatalf("date mismatch summary lacks exact-amount evidence: %s", dateSummary)
	}
	var dupSummary string
	if err := db.QueryRow(ctx, `SELECT summary FROM reconciliation_cases WHERE run_id=$1::uuid AND discrepancy_type='duplicate_internal' LIMIT 1`, result.RunID).Scan(&dupSummary); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dupSummary, "Duplicate internal postings") {
		t.Fatalf("duplicate internal summary unexpected: %s", dupSummary)
	}

	// The read-only runs endpoint returns the persisted run with its summary.
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/ops/reconciliation/runs", nil)
	getReq.Header.Set("Authorization", "Bearer "+jwt)
	getResp := httptest.NewRecorder()
	r.ServeHTTP(getResp, getReq)
	if getResp.Code != http.StatusOK {
		t.Fatalf("list runs: status=%d body=%s", getResp.Code, getResp.Body.String())
	}
	if !strings.Contains(getResp.Body.String(), result.RunID) {
		t.Fatalf("list runs missing run %s: %s", result.RunID, getResp.Body.String())
	}
	if !strings.Contains(getResp.Body.String(), `"matched"`) {
		t.Fatalf("list runs missing matched summary: %s", getResp.Body.String())
	}
}

func operationsTestID() string {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(data[:])
}
