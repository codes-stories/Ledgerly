package stripe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	stripego "github.com/stripe/stripe-go/v87"
	"github.com/stripe/stripe-go/v87/webhook"
)

var (
	ErrNotConfigured = errors.New("Stripe sandbox is not configured")
	ErrNotFound      = errors.New("account or funding intent not found")
	ErrConflict      = errors.New("idempotency key conflict")
	ErrSignature     = errors.New("invalid Stripe webhook signature")
)

type Gateway interface {
	CreatePaymentIntent(context.Context, *stripego.PaymentIntentCreateParams) (*stripego.PaymentIntent, error)
	RetrievePaymentIntent(context.Context, string) (*stripego.PaymentIntent, error)
}

type StripeGateway struct{ client *stripego.Client }

func NewGateway(secret string) *StripeGateway {
	return &StripeGateway{client: stripego.NewClient(secret)}
}
func (g *StripeGateway) CreatePaymentIntent(ctx context.Context, p *stripego.PaymentIntentCreateParams) (*stripego.PaymentIntent, error) {
	return g.client.V1PaymentIntents.Create(ctx, p)
}
func (g *StripeGateway) RetrievePaymentIntent(ctx context.Context, id string) (*stripego.PaymentIntent, error) {
	return g.client.V1PaymentIntents.Retrieve(ctx, id, nil)
}

type Service struct {
	db            *pgxpool.Pool
	gateway       Gateway
	webhookSecret string
}

func New(db *pgxpool.Pool, secretKey, webhookSecret string) *Service {
	var gateway Gateway
	if strings.HasPrefix(strings.TrimSpace(secretKey), "sk_test_") {
		gateway = NewGateway(secretKey)
	}
	return &Service{db: db, gateway: gateway, webhookSecret: webhookSecret}
}

type FundingIntent struct {
	ID              string `json:"id"`
	AccountID       string `json:"account_id"`
	StripePaymentID string `json:"stripe_payment_intent_id"`
	ClientSecret    string `json:"client_secret"`
	Amount          int64  `json:"amount_cents"`
	Currency        string `json:"currency"`
	Status          string `json:"status"`
	JournalID       string `json:"journal_transaction_id,omitempty"`
	Duplicate       bool   `json:"duplicate,omitempty"`
}

func (s *Service) CreateFundingIntent(ctx context.Context, user, account, key string, amount int64) (FundingIntent, error) {
	var out FundingIntent
	if s.gateway == nil || strings.TrimSpace(s.webhookSecret) == "" {
		return out, ErrNotConfigured
	}
	if amount < 50 || amount > 99_999_999 || len(key) < 8 || len(key) > 128 {
		return out, fmt.Errorf("amount_cents must be 50-99999999 and Idempotency-Key 8-128 characters")
	}
	hash := hashRequest(account, amount)
	scope := "stripe_funding:" + user + ":" + account
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	var idemID, fundingID string
	err = tx.QueryRow(ctx, `INSERT INTO idempotency_keys(scope,idempotency_key,request_hash) VALUES($1,$2,$3)
		ON CONFLICT(scope,idempotency_key) DO NOTHING RETURNING id::text`, scope, key, hash).Scan(&idemID)
	newIntent := true
	if errors.Is(err, pgx.ErrNoRows) {
		newIntent = false
		var oldHash string
		var oldFundingID *string
		if err := tx.QueryRow(ctx, `SELECT request_hash,funding_intent_id::text FROM idempotency_keys WHERE scope=$1 AND idempotency_key=$2 FOR UPDATE`, scope, key).Scan(&oldHash, &oldFundingID); err != nil {
			return out, err
		}
		if oldHash != hash {
			return out, ErrConflict
		}
		if oldFundingID == nil {
			return out, fmt.Errorf("funding request is still processing; retry")
		}
		fundingID = *oldFundingID
	} else if err != nil {
		return out, err
	}
	if newIntent {
		var ownerAccount string
		err = tx.QueryRow(ctx, `SELECT a.id::text FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id
			WHERE a.id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner' AND a.status='active' FOR UPDATE OF a`, account, user).Scan(&ownerAccount)
		if errors.Is(err, pgx.ErrNoRows) {
			return out, ErrNotFound
		}
		if err != nil {
			return out, err
		}
		err = tx.QueryRow(ctx, `INSERT INTO funding_intents(account_id,initiated_by,provider,amount,status)
			VALUES($1::uuid,$2::uuid,'stripe',$3,'pending') RETURNING id::text`, account, user, amount).Scan(&fundingID)
		if err != nil {
			return out, err
		}
		if _, err := tx.Exec(ctx, `UPDATE idempotency_keys SET funding_intent_id=$2::uuid WHERE id=$1::uuid`, idemID, fundingID); err != nil {
			return out, err
		}
	} else {
		if err := tx.QueryRow(ctx, `SELECT id::text,account_id::text,amount,currency,status,COALESCE(provider_payment_intent_id,''),COALESCE(journal_transaction_id::text,'') FROM funding_intents WHERE id=$1::uuid`, fundingID).
			Scan(&out.ID, &out.AccountID, &out.Amount, &out.Currency, &out.Status, &out.StripePaymentID, &out.JournalID); err != nil {
			return out, err
		}
		out.Duplicate = true
	}
	if err := tx.Commit(ctx); err != nil {
		return out, err
	}
	if out.ID == "" {
		out.ID, out.AccountID, out.Amount, out.Currency, out.Status = fundingID, account, amount, "USD", "pending"
	}
	var pi *stripego.PaymentIntent
	if out.StripePaymentID != "" {
		pi, err = s.gateway.RetrievePaymentIntent(ctx, out.StripePaymentID)
	} else {
		params := &stripego.PaymentIntentCreateParams{
			Amount: stripego.Int64(amount), Currency: stripego.String("usd"),
			Description:             stripego.String("Ledgerly sandbox account funding"),
			AutomaticPaymentMethods: &stripego.PaymentIntentCreateAutomaticPaymentMethodsParams{Enabled: stripego.Bool(true)},
			Metadata:                map[string]string{"ledgerly_funding_intent_id": fundingID, "ledgerly_account_id": account},
		}
		params.SetIdempotencyKey("ledgerly-funding-" + fundingID)
		pi, err = s.gateway.CreatePaymentIntent(ctx, params)
	}
	if err != nil {
		return out, fmt.Errorf("Stripe PaymentIntent request failed: %w", err)
	}
	if pi == nil || pi.ID == "" || pi.ClientSecret == "" {
		return out, fmt.Errorf("Stripe returned an incomplete PaymentIntent")
	}
	if _, err := s.db.Exec(ctx, `UPDATE funding_intents SET provider_payment_intent_id=$2,updated_at=NOW() WHERE id=$1::uuid AND (provider_payment_intent_id IS NULL OR provider_payment_intent_id=$2)`, fundingID, pi.ID); err != nil {
		return out, fmt.Errorf("persist Stripe PaymentIntent reference: %w", err)
	}
	out.StripePaymentID, out.ClientSecret = pi.ID, pi.ClientSecret
	return out, nil
}

func (s *Service) ProcessWebhook(ctx context.Context, payload []byte, signature string) error {
	if strings.TrimSpace(s.webhookSecret) == "" {
		return ErrNotConfigured
	}
	event, err := webhook.ConstructEvent(payload, signature, s.webhookSecret)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSignature, err)
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO webhook_events(provider,provider_event_id,event_type,payload,status)
		VALUES('stripe',$1,$2,$3::jsonb,'received') ON CONFLICT(provider,provider_event_id) DO NOTHING`, event.ID, string(event.Type), string(payload))
	if err != nil {
		return err
	}
	var eventID, status string
	err = tx.QueryRow(ctx, `SELECT id::text,status FROM webhook_events WHERE provider='stripe' AND provider_event_id=$1 FOR UPDATE`, event.ID).Scan(&eventID, &status)
	if err != nil {
		return err
	}
	if status == "processed" || status == "ignored" {
		return tx.Commit(ctx)
	}
	if event.Type == stripego.EventTypePaymentIntentSucceeded || event.Type == stripego.EventTypePaymentIntentPaymentFailed {
		var pi stripego.PaymentIntent
		if err := json.Unmarshal(event.Data.Raw, &pi); err != nil {
			return fmt.Errorf("decode Stripe PaymentIntent: %w", err)
		}
		var fundingID, account, fundingStatus string
		var amount int64
		err := tx.QueryRow(ctx, `SELECT id::text,account_id::text,amount,status FROM funding_intents WHERE provider='stripe' AND provider_payment_intent_id=$1 FOR UPDATE`, pi.ID).
			Scan(&fundingID, &account, &amount, &fundingStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = tx.Exec(ctx, `UPDATE webhook_events SET status='ignored',processed_at=NOW() WHERE id=$1::uuid`, eventID)
			if err != nil {
				return err
			}
			return tx.Commit(ctx)
		}
		if err != nil {
			return err
		}
		if pi.Metadata["ledgerly_funding_intent_id"] != fundingID || pi.Metadata["ledgerly_account_id"] != account || pi.Amount != amount || !strings.EqualFold(string(pi.Currency), "usd") {
			return fmt.Errorf("Stripe PaymentIntent does not match funding intent (funding=%q account=%q amount=%d currency=%q)", pi.Metadata["ledgerly_funding_intent_id"], pi.Metadata["ledgerly_account_id"], pi.Amount, pi.Currency)
		}
		if event.Type == stripego.EventTypePaymentIntentSucceeded {
			if string(pi.Status) != "succeeded" || pi.AmountReceived != amount {
				return fmt.Errorf("Stripe success event does not show the full amount received")
			}
			if fundingStatus != "succeeded" {
				journalID, err := postFundingJournal(ctx, tx, account, amount, fundingID)
				if err != nil {
					return err
				}
				_, err = tx.Exec(ctx, `UPDATE funding_intents SET status='succeeded',journal_transaction_id=$2::uuid,updated_at=NOW() WHERE id=$1::uuid`, fundingID, journalID)
				if err != nil {
					return err
				}
			}
		} else if fundingStatus != "succeeded" {
			if _, err := tx.Exec(ctx, `UPDATE funding_intents SET status='failed',updated_at=NOW() WHERE id=$1::uuid`, fundingID); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE webhook_events SET status='processed',processed_at=NOW(),failure_reason=NULL WHERE id=$1::uuid`, eventID); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(ctx, `UPDATE webhook_events SET status='ignored',processed_at=NOW() WHERE id=$1::uuid`, eventID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func postFundingJournal(ctx context.Context, tx pgx.Tx, account string, amount int64, fundingID string) (string, error) {
	var liability, cash, journalID string
	if err := tx.QueryRow(ctx, `SELECT id::text FROM ledger_accounts WHERE account_id=$1::uuid AND account_type='liability'`, account).Scan(&liability); err != nil {
		return "", err
	}
	if err := tx.QueryRow(ctx, `SELECT id::text FROM ledger_accounts WHERE code='SYS_BANK_CASH_USD'`).Scan(&cash); err != nil {
		return "", err
	}
	ref := "STRIPE-" + strings.ToUpper(strings.ReplaceAll(fundingID, "-", ""))
	if err := tx.QueryRow(ctx, `INSERT INTO journal_transactions(reference,transaction_type,description,status) VALUES($1,'stripe_funding','Verified Stripe sandbox funding','draft') RETURNING id::text`, ref).Scan(&journalID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO journal_entries(journal_transaction_id,ledger_account_id,direction,amount,currency)
		VALUES($1::uuid,$2::uuid,'debit',$3,'USD'),($1::uuid,$4::uuid,'credit',$3,'USD')`, journalID, cash, amount, liability); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE journal_transactions SET status='posted' WHERE id=$1::uuid`, journalID); err != nil {
		return "", err
	}
	return journalID, nil
}

func hashRequest(account string, amount int64) string {
	data, _ := json.Marshal([]any{account, amount, "USD"})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
