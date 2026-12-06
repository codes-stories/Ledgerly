package plaid

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

var (
	ErrNotConfigured = errors.New("Plaid Sandbox is not configured")
	ErrNotFound      = errors.New("account or Plaid Item not found")
	ErrConflict      = errors.New("Plaid Item is already connected")
)

type Service struct {
	db         *pgxpool.Pool
	provider   Provider
	encryption []byte
	webhookURL string
}

func New(db *pgxpool.Pool, clientID, secret, encryptionKey, webhookURL string) *Service {
	var provider Provider
	if strings.TrimSpace(clientID) != "" && strings.TrimSpace(secret) != "" {
		provider = NewSDKProvider(clientID, secret)
	}
	key, _ := base64.StdEncoding.DecodeString(encryptionKey)
	return &Service{db: db, provider: provider, encryption: key, webhookURL: webhookURL}
}

func NewWithProvider(db *pgxpool.Pool, provider Provider, encryptionKey []byte, webhookURL string) *Service {
	return &Service{db: db, provider: provider, encryption: append([]byte(nil), encryptionKey...), webhookURL: webhookURL}
}

type LinkedBankAccount struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Official string `json:"official_name,omitempty"`
	Mask     string `json:"mask,omitempty"`
	Type     string `json:"type"`
	Subtype  string `json:"subtype,omitempty"`
	Currency string `json:"currency"`
}

type LinkedItem struct {
	ID       string              `json:"id"`
	ItemID   string              `json:"plaid_item_id"`
	Status   string              `json:"status,omitempty"`
	Accounts []LinkedBankAccount `json:"accounts"`
}

type SyncResult struct {
	Added    int    `json:"added"`
	Modified int    `json:"modified"`
	Removed  int    `json:"removed"`
	Cursor   string `json:"cursor"`
}

type ExternalTransaction struct {
	ID          string `json:"id"`
	ProviderID  string `json:"provider_transaction_id"`
	Amount      int64  `json:"amount_cents"`
	Currency    string `json:"currency"`
	Name        string `json:"name"`
	Merchant    string `json:"merchant_name,omitempty"`
	Date        string `json:"transaction_date"`
	Pending     bool   `json:"is_pending"`
	Status      string `json:"status"`
	AccountName string `json:"external_account_name"`
	AccountMask string `json:"external_account_mask,omitempty"`
}

func (s *Service) LinkToken(ctx context.Context, user, account string) (string, error) {
	if s.provider == nil {
		return "", ErrNotConfigured
	}
	if err := s.ownedAccount(ctx, user, account); err != nil {
		return "", err
	}
	token, err := s.provider.CreateLinkToken(ctx, user, s.webhookURL)
	if err != nil {
		return "", err
	}
	return token, nil
}

func (s *Service) Exchange(ctx context.Context, user, account, publicToken string) (LinkedItem, error) {
	var out LinkedItem
	if s.provider == nil {
		return out, ErrNotConfigured
	}
	aead, err := s.aead()
	if err != nil {
		return out, err
	}
	if publicToken == "" || len(publicToken) > 1024 {
		return out, fmt.Errorf("public_token is required")
	}
	if err := s.ownedAccount(ctx, user, account); err != nil {
		return out, err
	}
	result, err := s.provider.ExchangePublicToken(ctx, publicToken)
	if err != nil {
		return out, err
	}
	if result.ItemID == "" || result.AccessToken == "" || len(result.Accounts) == 0 {
		return out, fmt.Errorf("Plaid returned incomplete Item details")
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return out, err
	}
	ciphertext := aead.Seal(nil, nonce, []byte(result.AccessToken), nil)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `INSERT INTO plaid_items(account_id,provider_item_id,encrypted_access_token,token_nonce)
		VALUES($1::uuid,$2,$3,$4) ON CONFLICT(provider_item_id) DO NOTHING RETURNING id::text`, account, result.ItemID, ciphertext, nonce).Scan(&out.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrConflict
	}
	if err != nil {
		return out, err
	}
	out.ItemID = result.ItemID
	for _, bankAccount := range result.Accounts {
		currency := strings.ToUpper(bankAccount.Currency)
		if len(bankAccount.ProviderID) == 0 || len(currency) != 3 {
			return out, fmt.Errorf("Plaid returned invalid external account details")
		}
		var linked LinkedBankAccount
		err := tx.QueryRow(ctx, `INSERT INTO external_bank_accounts(plaid_item_id,provider_account_id,name,official_name,mask,account_type,account_subtype,currency)
			VALUES($1::uuid,$2,$3,NULLIF($4,''),NULLIF($5,''),$6,NULLIF($7,''),$8)
			RETURNING id::text,name,COALESCE(official_name,''),COALESCE(mask,''),account_type,COALESCE(account_subtype,''),currency`,
			out.ID, bankAccount.ProviderID, bankAccount.Name, bankAccount.Official, bankAccount.Mask, bankAccount.Type, bankAccount.Subtype, currency).
			Scan(&linked.ID, &linked.Name, &linked.Official, &linked.Mask, &linked.Type, &linked.Subtype, &linked.Currency)
		if err != nil {
			return out, err
		}
		out.Accounts = append(out.Accounts, linked)
	}
	if err := tx.Commit(ctx); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Service) Sync(ctx context.Context, user, account, itemID string) (SyncResult, error) {
	var result SyncResult
	if s.provider == nil {
		return result, ErrNotConfigured
	}
	aead, err := s.aead()
	if err != nil {
		return result, err
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	var itemDBID, cursor string
	var cipherText, nonce []byte
	err = tx.QueryRow(ctx, `SELECT pi.id::text,pi.encrypted_access_token,pi.token_nonce,pi.transactions_cursor
		FROM plaid_items pi JOIN accounts a ON a.id=pi.account_id JOIN business_members bm ON bm.business_id=a.business_id
		WHERE pi.provider_item_id=$1 AND pi.account_id=$2::uuid AND bm.user_id=$3::uuid AND bm.role='owner' AND pi.status='active'
		FOR UPDATE OF pi`, itemID, account, user).Scan(&itemDBID, &cipherText, &nonce, &cursor)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, ErrNotFound
	}
	if err != nil {
		return result, err
	}
	accessToken, err := aead.Open(nil, nonce, []byte(cipherText), nil)
	if err != nil {
		return result, fmt.Errorf("decrypt Plaid access token: %w", err)
	}
	for {
		previousCursor := cursor
		page, err := s.provider.SyncTransactions(ctx, string(accessToken), cursor)
		if err != nil {
			return result, err
		}
		for _, item := range page.Added {
			if err := s.upsertTransaction(ctx, tx, itemDBID, item); err != nil {
				return result, err
			}
			result.Added++
		}
		for _, item := range page.Modified {
			if err := s.upsertTransaction(ctx, tx, itemDBID, item); err != nil {
				return result, err
			}
			result.Modified++
		}
		for _, item := range page.Removed {
			if _, err := tx.Exec(ctx, `UPDATE external_transactions et SET status='removed',updated_at=NOW()
				FROM external_bank_accounts eba WHERE eba.id=et.external_bank_account_id AND eba.plaid_item_id=$1::uuid
				AND et.provider_transaction_id=$2 AND ($3='' OR eba.provider_account_id=$3)`, itemDBID, item.ProviderID, item.AccountID); err != nil {
				return result, err
			}
			result.Removed++
		}
		if page.Next != "" {
			if _, err := tx.Exec(ctx, `UPDATE plaid_items SET transactions_cursor=$2,updated_at=NOW() WHERE id=$1::uuid`, itemDBID, page.Next); err != nil {
				return result, err
			}
		}
		if !page.HasMore {
			cursor = page.Next
			break
		}
		if page.Next == "" || page.Next == previousCursor {
			return result, fmt.Errorf("Plaid transactions sync returned has_more without a cursor")
		}
		cursor = page.Next
	}
	result.Cursor = cursor
	if err := tx.Commit(ctx); err != nil {
		return result, err
	}
	return result, nil
}

func (s *Service) ListItems(ctx context.Context, user, account string) ([]LinkedItem, error) {
	if err := s.ownedAccount(ctx, user, account); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `SELECT pi.id::text,pi.provider_item_id,pi.status,eba.id::text,eba.name,
		COALESCE(eba.official_name,''),COALESCE(eba.mask,''),eba.account_type,COALESCE(eba.account_subtype,''),eba.currency
		FROM plaid_items pi JOIN accounts a ON a.id=pi.account_id
		JOIN business_members bm ON bm.business_id=a.business_id AND bm.user_id=$2::uuid AND bm.role='owner'
		LEFT JOIN external_bank_accounts eba ON eba.plaid_item_id=pi.id
		WHERE pi.account_id=$1::uuid ORDER BY pi.created_at DESC,eba.created_at`, account, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []LinkedItem{}
	indexes := map[string]int{}
	for rows.Next() {
		var itemID, providerID, status string
		var bankID, name, official, mask, kind, subtype, currency *string
		if err := rows.Scan(&itemID, &providerID, &status, &bankID, &name, &official, &mask, &kind, &subtype, &currency); err != nil {
			return nil, err
		}
		index, exists := indexes[itemID]
		if !exists {
			index = len(items)
			indexes[itemID] = index
			items = append(items, LinkedItem{ID: itemID, ItemID: providerID, Status: status, Accounts: []LinkedBankAccount{}})
		}
		if bankID != nil {
			items[index].Accounts = append(items[index].Accounts, LinkedBankAccount{ID: *bankID, Name: value(name), Official: value(official), Mask: value(mask), Type: value(kind), Subtype: value(subtype), Currency: value(currency)})
		}
	}
	return items, rows.Err()
}

func value(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func (s *Service) ListExternalTransactions(ctx context.Context, user, account string) ([]ExternalTransaction, error) {
	rows, err := s.db.Query(ctx, `SELECT et.id::text,et.provider_transaction_id,et.amount,et.currency,et.name,COALESCE(et.merchant_name,''),
		et.transaction_date::text,et.is_pending,et.status,eba.name,COALESCE(eba.mask,'')
		FROM external_transactions et JOIN external_bank_accounts eba ON eba.id=et.external_bank_account_id
		JOIN plaid_items pi ON pi.id=eba.plaid_item_id JOIN business_members bm ON bm.business_id=(SELECT business_id FROM accounts WHERE id=pi.account_id)
		WHERE pi.account_id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner' AND et.status<>'removed'
		ORDER BY et.transaction_date DESC,et.created_at DESC LIMIT 500`, account, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExternalTransaction{}
	for rows.Next() {
		var item ExternalTransaction
		if err := rows.Scan(&item.ID, &item.ProviderID, &item.Amount, &item.Currency, &item.Name, &item.Merchant, &item.Date, &item.Pending, &item.Status, &item.AccountName, &item.AccountMask); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Service) upsertTransaction(ctx context.Context, tx pgx.Tx, itemID string, item BankTransaction) error {
	amount, err := amountToCents(item.Amount)
	if err != nil {
		return fmt.Errorf("transaction %q has invalid amount: %w", item.ProviderID, err)
	}
	currency := strings.ToUpper(item.Currency)
	if len(currency) != 3 || item.ProviderID == "" || item.AccountID == "" {
		return fmt.Errorf("Plaid transaction is missing its provider reference, account, or currency")
	}
	date, err := time.Parse("2006-01-02", item.Date)
	if err != nil {
		return fmt.Errorf("transaction %q has invalid date: %w", item.ProviderID, err)
	}
	name := strings.TrimSpace(item.Name)
	if name == "" {
		name = "Unknown transaction"
	}
	status := "posted"
	if item.Pending {
		status = "pending"
	}
	command, err := tx.Exec(ctx, `INSERT INTO external_transactions(external_bank_account_id,provider_transaction_id,amount,currency,name,merchant_name,transaction_date,is_pending,status)
		SELECT eba.id,$3,$4,$5,$6,NULLIF($7,''),$8,$9,$10 FROM external_bank_accounts eba
		WHERE eba.plaid_item_id=$1::uuid AND eba.provider_account_id=$2
		ON CONFLICT(external_bank_account_id,provider_transaction_id) DO UPDATE SET amount=EXCLUDED.amount,currency=EXCLUDED.currency,
		name=EXCLUDED.name,merchant_name=EXCLUDED.merchant_name,transaction_date=EXCLUDED.transaction_date,is_pending=EXCLUDED.is_pending,status=EXCLUDED.status,updated_at=NOW()`,
		itemID, item.AccountID, item.ProviderID, amount, currency, name, item.Merchant, date, item.Pending, status)
	if err != nil {
		return err
	}
	if command.RowsAffected() == 0 {
		return fmt.Errorf("Plaid transaction references an unlinked account")
	}
	return nil
}

func (s *Service) ownedAccount(ctx context.Context, user, account string) error {
	var id string
	err := s.db.QueryRow(ctx, `SELECT a.id::text FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id
		WHERE a.id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner'`, account, user).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Service) aead() (cipher.AEAD, error) {
	if len(s.encryption) != 32 {
		return nil, fmt.Errorf("PLAID_ENCRYPTION_KEY must be base64-encoded 32 bytes")
	}
	block, err := aes.NewCipher(s.encryption)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func amountToCents(amount decimal.Decimal) (int64, error) {
	if !amount.Equal(amount.Round(2)) {
		return 0, fmt.Errorf("more than two fractional digits")
	}
	centsDecimal := amount.Mul(decimal.NewFromInt(100))
	if !centsDecimal.BigInt().IsInt64() {
		return 0, fmt.Errorf("amount exceeds supported integer-cent range")
	}
	cents := centsDecimal.IntPart()
	return cents, nil
}
