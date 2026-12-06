package beneficiary

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound = errors.New("account not found")
	ErrInvalid  = errors.New("invalid beneficiary details")
)

type Service struct{ db *pgxpool.Pool }

func New(db *pgxpool.Pool) *Service { return &Service{db: db} }

type VerifyInput struct {
	Email               string `json:"email"`
	Mobile              string `json:"mobile"`
	Name                string `json:"name"`
	Destination         string `json:"destination_identifier"`
	BankName            string `json:"bank_name"`
	RoutingDetails      string `json:"routing_details"`
	ExternalAttestation bool   `json:"external_attestation"`
}

type Beneficiary struct {
	ID                 string `json:"id"`
	Type               string `json:"beneficiary_type"`
	Name               string `json:"verified_name"`
	BusinessName       string `json:"business_name,omitempty"`
	DestinationMask    string `json:"destination_mask"`
	BankName           string `json:"bank_name,omitempty"`
	RoutingMask        string `json:"routing_mask,omitempty"`
	VerificationStatus string `json:"verification_status"`
	Notice             string `json:"notice"`
}

var mobilePattern = regexp.MustCompile(`^[+0-9 ()-]{7,24}$`)
var identifierPattern = regexp.MustCompile(`^[a-zA-Z0-9-]{4,64}$`)

func (s *Service) Verify(ctx context.Context, userID, accountID string, input VerifyInput) (Beneficiary, error) {
	input.Email = strings.ToLower(strings.TrimSpace(input.Email))
	input.Mobile = strings.TrimSpace(input.Mobile)
	input.Name = strings.TrimSpace(input.Name)
	input.Destination = strings.TrimSpace(input.Destination)
	input.BankName = strings.TrimSpace(input.BankName)
	input.RoutingDetails = strings.TrimSpace(input.RoutingDetails)
	if input.Name == "" || len(input.Name) > 120 || !identifierPattern.MatchString(input.Destination) ||
		(input.Email != "" && (!validEmail(input.Email) || len(input.Email) > 254)) ||
		(input.Mobile != "" && !mobilePattern.MatchString(input.Mobile)) || len(input.BankName) > 120 || len(input.RoutingDetails) > 64 {
		return Beneficiary{}, ErrInvalid
	}
	if err := s.ownedAccount(ctx, userID, accountID); err != nil {
		return Beneficiary{}, err
	}

	// A Ledgerly match requires both the registered email and exact Ledgerly account
	// destination. Email or mobile alone never validates account ownership.
	if input.Email != "" {
		var found Beneficiary
		var rawDestination, recipientAccountID string
		err := s.db.QueryRow(ctx, `SELECT u.id::text,u.full_name,b.display_name,a.account_number,a.id::text
			FROM users u JOIN business_members bm ON bm.user_id=u.id AND bm.role='owner'
			JOIN businesses b ON b.id=bm.business_id JOIN accounts a ON a.business_id=b.id AND a.status='active'
			WHERE lower(u.email)=$1 AND a.account_number=$2 AND u.status='active' LIMIT 1`, input.Email, input.Destination).
			Scan(&found.ID, &found.Name, &found.BusinessName, &rawDestination, &recipientAccountID)
		if err == nil {
			if !strings.EqualFold(input.Name, found.Name) {
				return Beneficiary{}, fmt.Errorf("recipient name does not match the Ledgerly account profile")
			}
			found.DestinationMask = mask(rawDestination)
			found.Type, found.VerificationStatus = "ledgerly", "ledgerly_account_verified"
			found.Notice = "Ledgerly internal account matched by registered email and account number. This does not verify any external bank account."
			return s.persist(ctx, userID, accountID, input, found, "matched_internal_account")
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Beneficiary{}, err
		}
	}
	if !input.ExternalAttestation {
		return Beneficiary{}, fmt.Errorf("recipient could not be verified; use external beneficiary onboarding to continue")
	}
	external := Beneficiary{Type: "external", Name: input.Name, DestinationMask: mask(input.Destination), BankName: input.BankName, RoutingMask: maskOptional(input.RoutingDetails), VerificationStatus: "customer_attested", Notice: "External beneficiary. Ledgerly has not verified account ownership; you attested that you checked these details independently. Transfers remain simulated."}
	return s.persist(ctx, userID, accountID, input, external, "customer_attested")
}

func (s *Service) Get(ctx context.Context, userID, accountID, beneficiaryID string) (Beneficiary, error) {
	var item Beneficiary
	err := s.db.QueryRow(ctx, `SELECT ben.id::text,ben.beneficiary_type,ben.display_name,COALESCE(b.display_name,''),ben.destination_mask,COALESCE(ben.bank_name,''),COALESCE(ben.routing_mask,''),ben.verification_status
		FROM beneficiaries ben JOIN accounts payer ON payer.id=ben.payer_account_id
		JOIN business_members bm ON bm.business_id=payer.business_id AND bm.user_id=$2::uuid AND bm.role='owner'
		LEFT JOIN business_members rbm ON rbm.user_id=ben.ledgerly_user_id AND rbm.role='owner'
		LEFT JOIN businesses b ON b.id=rbm.business_id
		WHERE ben.id=$1::uuid AND ben.payer_account_id=$3::uuid LIMIT 1`, beneficiaryID, userID, accountID).
		Scan(&item.ID, &item.Type, &item.Name, &item.BusinessName, &item.DestinationMask, &item.BankName, &item.RoutingMask, &item.VerificationStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return Beneficiary{}, ErrNotFound
	}
	if err == nil {
		if item.Type == "ledgerly" {
			item.Notice = "Ledgerly internal account matched by registered email and account number. This does not verify any external bank account."
		} else {
			item.Notice = "External beneficiary. Ledgerly has not verified account ownership; transfers remain simulated."
		}
	}
	return item, err
}

func (s *Service) persist(ctx context.Context, userID, accountID string, input VerifyInput, item Beneficiary, verification string) (Beneficiary, error) {
	fingerprint := sha256.Sum256([]byte(strings.ToUpper(input.Destination)))
	var ledgerlyUser any
	if item.Type == "ledgerly" {
		ledgerlyUser = item.ID
	}
	// The raw destination identifier is intentionally discarded after matching.
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Beneficiary{}, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `INSERT INTO beneficiaries(payer_account_id,ledgerly_user_id,beneficiary_type,display_name,email,mobile,destination_fingerprint,destination_mask,bank_name,routing_mask,verification_status,verified_at)
		VALUES($1::uuid,$2::uuid,$3,$4,NULLIF($5,''),NULLIF($6,''),$7,$8,NULLIF($9,''),NULLIF($10,''),$11,CASE WHEN $3='ledgerly' THEN NOW() END)
		ON CONFLICT(payer_account_id,destination_fingerprint) DO UPDATE SET ledgerly_user_id=EXCLUDED.ledgerly_user_id,beneficiary_type=EXCLUDED.beneficiary_type,display_name=EXCLUDED.display_name,email=EXCLUDED.email,mobile=EXCLUDED.mobile,destination_mask=EXCLUDED.destination_mask,bank_name=EXCLUDED.bank_name,routing_mask=EXCLUDED.routing_mask,verification_status=EXCLUDED.verification_status,verified_at=EXCLUDED.verified_at,updated_at=NOW()
		RETURNING id::text`, accountID, ledgerlyUser, item.Type, item.Name, input.Email, input.Mobile, hex.EncodeToString(fingerprint[:]), item.DestinationMask, item.BankName, item.RoutingMask, item.VerificationStatus).Scan(&item.ID)
	if err != nil {
		return Beneficiary{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO beneficiary_verifications(beneficiary_id,initiated_by,status,method,details)
		VALUES($1::uuid,$2::uuid,$3,$4,jsonb_build_object('attestation', $5::boolean))`, item.ID, userID, verification, item.Type, input.ExternalAttestation); err != nil {
		return Beneficiary{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Beneficiary{}, err
	}
	return item, nil
}

func (s *Service) ownedAccount(ctx context.Context, userID, accountID string) error {
	var id string
	err := s.db.QueryRow(ctx, `SELECT a.id::text FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id WHERE a.id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner' AND a.status='active'`, accountID, userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func validEmail(value string) bool {
	parsed, err := mail.ParseAddress(value)
	return err == nil && parsed.Address == value
}

func mask(identifier string) string {
	if len(identifier) <= 4 {
		return "•••• " + identifier
	}
	return "•••• " + identifier[len(identifier)-4:]
}

func maskOptional(value string) string {
	if value == "" {
		return ""
	}
	return mask(value)
}
