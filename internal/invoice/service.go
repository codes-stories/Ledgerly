package invoice

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"errors"
	"github.com/go-pdf/fpdf"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	taxpkg "github.com/your-github-username/ledgerly/internal/tax"
)

type Service struct{ db *pgxpool.Pool }

var errNotAuthorized = fmt.Errorf("invoice not found or not authorized")

func New(db *pgxpool.Pool) *Service { return &Service{db: db} }

type ItemInput struct {
	Description string `json:"description"`
	Quantity    int64  `json:"quantity"`
	UnitAmount  int64  `json:"unit_amount_cents"`
	HSNSAC      string `json:"hsn_sac"`
	Taxable     bool   `json:"taxable"`
}

type CreateInput struct {
	JurisdictionCode      string      `json:"jurisdiction_code"`
	TransactionType       string      `json:"transaction_type"`
	RecipientName         string      `json:"recipient_name"`
	RecipientBusinessName string      `json:"recipient_business_name"`
	RecipientAddress      string      `json:"recipient_billing_address"`
	RecipientGSTIN        string      `json:"recipient_gstin"`
	SupplierAddress       string      `json:"supplier_registered_address"`
	SupplierGSTIN         string      `json:"supplier_gstin"`
	PlaceOfSupply         string      `json:"place_of_supply"`
	PaymentID             string      `json:"payment_id"`
	PaymentReference      string      `json:"payment_reference"`
	SettlementReference   string      `json:"settlement_reference"`
	ReverseCharge         bool        `json:"reverse_charge"`
	AuthorizedSignatory   string      `json:"authorized_signatory"`
	Items                 []ItemInput `json:"items"`
}

type Invoice struct {
	ID                  string                    `json:"id"`
	Number              string                    `json:"invoice_number"`
	Jurisdiction        string                    `json:"jurisdiction_code"`
	Currency            string                    `json:"currency"`
	IssueDate           string                    `json:"issue_date"`
	Status              string                    `json:"status"`
	Subtotal            int64                     `json:"subtotal_cents"`
	Fees                int64                     `json:"fee_cents"`
	Tax                 int64                     `json:"tax_cents"`
	Total               int64                     `json:"total_cents"`
	Paid                int64                     `json:"paid_cents"`
	Balance             int64                     `json:"balance_due_cents"`
	AmountWords         string                    `json:"amount_in_words"`
	Supplier            map[string]any            `json:"supplier"`
	Recipient           map[string]any            `json:"recipient"`
	Items               []ItemInput               `json:"items"`
	TaxComponents       []taxpkg.AppliedComponent `json:"tax_components"`
	PaymentReference    string                    `json:"payment_reference,omitempty"`
	SettlementReference string                    `json:"settlement_reference,omitempty"`
	ReverseCharge       bool                      `json:"reverse_charge"`
	Signatory           string                    `json:"authorized_signatory,omitempty"`
}

type TaxSnapshot struct {
	ID         string                    `json:"id"`
	Components []taxpkg.AppliedComponent `json:"components"`
}

func (s *Service) Create(ctx context.Context, userID, accountID string, in CreateInput) (Invoice, error) {
	in.JurisdictionCode = strings.ToUpper(strings.TrimSpace(in.JurisdictionCode))
	in.TransactionType = strings.TrimSpace(in.TransactionType)
	if len(in.JurisdictionCode) < 2 || len(in.TransactionType) == 0 || len(in.TransactionType) > 80 || len(in.Items) == 0 || len(in.Items) > 100 || len(in.RecipientName) == 0 || len(in.RecipientName) > 160 || len(in.RecipientAddress) > 1000 || len(in.RecipientGSTIN) > 64 || len(in.SupplierAddress) == 0 || len(in.SupplierAddress) > 1000 || len(in.SupplierGSTIN) > 64 || len(in.PlaceOfSupply) > 120 || len(in.AuthorizedSignatory) > 160 {
		return Invoice{}, fmt.Errorf("invalid invoice details")
	}
	var businessID, legalName, currency string
	err := s.db.QueryRow(ctx, `SELECT b.id::text,b.legal_name,a.currency FROM accounts a JOIN businesses b ON b.id=a.business_id JOIN business_members bm ON bm.business_id=b.id WHERE a.id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner' AND a.status='active'`, accountID, userID).Scan(&businessID, &legalName, &currency)
	if errorsNotFound(err) {
		return Invoice{}, fmt.Errorf("account not found")
	}
	if err != nil {
		return Invoice{}, err
	}
	var jurisdictionCurrency string
	var jurisdictionEnabled bool
	if err := s.db.QueryRow(ctx, `SELECT currency,enabled FROM tax_jurisdictions WHERE code=$1`, in.JurisdictionCode).Scan(&jurisdictionCurrency, &jurisdictionEnabled); errorsNotFound(err) {
		return Invoice{}, fmt.Errorf("tax jurisdiction is not configured")
	} else if err != nil {
		return Invoice{}, err
	}
	if !jurisdictionEnabled || jurisdictionCurrency != currency {
		return Invoice{}, fmt.Errorf("jurisdiction is disabled or its currency does not match the account")
	}
	var subtotal int64
	for _, item := range in.Items {
		if strings.TrimSpace(item.Description) == "" || len(item.Description) > 240 || item.Quantity <= 0 || item.UnitAmount < 0 || item.UnitAmount > 100_000_000 || len(item.HSNSAC) > 32 || (item.UnitAmount != 0 && item.Quantity > math.MaxInt64/item.UnitAmount) {
			return Invoice{}, fmt.Errorf("invalid invoice item")
		}
		line := item.Quantity * item.UnitAmount
		if subtotal > math.MaxInt64-line {
			return Invoice{}, fmt.Errorf("invoice subtotal exceeds supported range")
		}
		subtotal += line
	}
	var paymentReference, settlementReference string
	if in.PaymentID != "" {
		err := s.db.QueryRow(ctx, `SELECT p.reference,COALESCE(sr.settlement_reference,'') FROM payments p JOIN accounts a ON a.id=p.account_id JOIN business_members bm ON bm.business_id=a.business_id LEFT JOIN settlement_records sr ON sr.payment_id=p.id WHERE p.id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner'`, in.PaymentID, userID).Scan(&paymentReference, &settlementReference)
		if err != nil {
			return Invoice{}, fmt.Errorf("payment reference is not available to this business")
		}
	} else {
		paymentReference, settlementReference = strings.TrimSpace(in.PaymentReference), strings.TrimSpace(in.SettlementReference)
	}
	components, taxAmount, ruleID, taxableAmount, err := s.calculateTax(ctx, in.JurisdictionCode, in.TransactionType, in.Items)
	if err != nil {
		return Invoice{}, err
	}
	total := subtotal + taxAmount
	if total < subtotal {
		return Invoice{}, fmt.Errorf("invoice total exceeds supported range")
	}
	supplier := map[string]any{"legal_name": legalName, "registered_address": strings.TrimSpace(in.SupplierAddress), "gstin": strings.TrimSpace(in.SupplierGSTIN)}
	recipient := map[string]any{"legal_name": strings.TrimSpace(in.RecipientName), "business_name": strings.TrimSpace(in.RecipientBusinessName), "billing_address": strings.TrimSpace(in.RecipientAddress), "gstin": strings.TrimSpace(in.RecipientGSTIN)}
	snapshot := map[string]any{"components": components, "taxable_amount_minor": taxableAmount, "basis": "underlying_service"}
	supplierJSON, _ := json.Marshal(supplier)
	recipientJSON, _ := json.Marshal(recipient)
	snapshotJSON, _ := json.Marshal(snapshot)
	number, err := invoiceNumber()
	if err != nil {
		return Invoice{}, err
	}
	issued := time.Now().UTC().Format("2006-01-02")
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Invoice{}, err
	}
	defer tx.Rollback(ctx)
	out := Invoice{Number: number, Jurisdiction: in.JurisdictionCode, Currency: currency, IssueDate: issued, Status: "issued", Subtotal: subtotal, Tax: taxAmount, Total: total, Balance: total, AmountWords: amountInWords(total, currency), Supplier: supplier, Recipient: recipient, Items: in.Items, TaxComponents: components, PaymentReference: paymentReference, SettlementReference: settlementReference, ReverseCharge: in.ReverseCharge, Signatory: strings.TrimSpace(in.AuthorizedSignatory)}
	err = tx.QueryRow(ctx, `INSERT INTO invoices(account_id,payment_id,issuer_user_id,invoice_number,jurisdiction_code,currency,issue_date,status,supplier_snapshot,recipient_snapshot,subtotal,fee_amount,tax_amount,total_amount,paid_amount,tax_rule_version_id)
		VALUES($1::uuid,NULLIF($2,'')::uuid,$3::uuid,$4,$5,$6,$7::date,'issued',$8::jsonb,$9::jsonb,$10,0,$11,$12,0,NULLIF($13,'')::uuid) RETURNING id::text`, accountID, in.PaymentID, userID, number, in.JurisdictionCode, currency, issued, string(supplierJSON), string(recipientJSON), subtotal, taxAmount, total, ruleID).Scan(&out.ID)
	if err != nil {
		return Invoice{}, err
	}
	for _, item := range in.Items {
		if _, err := tx.Exec(ctx, `INSERT INTO invoice_items(invoice_id,description,quantity,unit_amount,hsn_sac,taxable) VALUES($1::uuid,$2,$3,$4,NULLIF($5,''),$6)`, out.ID, strings.TrimSpace(item.Description), item.Quantity, item.UnitAmount, strings.TrimSpace(item.HSNSAC), item.Taxable); err != nil {
			return Invoice{}, err
		}
	}
	for _, component := range components {
		if _, err := tx.Exec(ctx, `INSERT INTO invoice_tax_components(invoice_id,component_code,label,rate_basis_points,amount) VALUES($1::uuid,$2,$3,$4,$5)`, out.ID, component.Code, component.Label, component.RateBasisPoints, component.Amount); err != nil {
			return Invoice{}, err
		}
	}
	if ruleID != "" {
		if _, err := tx.Exec(ctx, `INSERT INTO tax_calculations(payment_id,tax_rule_version_id,transaction_type,tax_basis,taxable_amount,tax_amount,currency,component_snapshot)
			VALUES(NULLIF($1,'')::uuid,$2::uuid,$3,'underlying_service',$4,$5,$6,$7::jsonb)`, in.PaymentID, ruleID, in.TransactionType, taxableAmount, taxAmount, currency, string(snapshotJSON)); err != nil {
			return Invoice{}, err
		}
	}
	pdf, err := renderPDF(out)
	if err != nil {
		return Invoice{}, err
	}
	digest := sha256.Sum256(pdf)
	if _, err := tx.Exec(ctx, `INSERT INTO invoice_documents(invoice_id,document_bytes,sha256) VALUES($1::uuid,$2,$3)`, out.ID, pdf, hex.EncodeToString(digest[:])); err != nil {
		return Invoice{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Invoice{}, err
	}
	return out, nil
}

func (s *Service) calculateTax(ctx context.Context, jurisdiction, transactionType string, items []ItemInput) ([]taxpkg.AppliedComponent, int64, string, int64, error) {
	var versionID, basis, rounding string
	var rate int64
	var raw []byte
	var validFrom time.Time
	err := s.db.QueryRow(ctx, `SELECT v.id::text,r.tax_basis,v.rate_basis_points,v.components,v.rounding_mode,r.valid_from
		FROM tax_rules r JOIN tax_jurisdictions j ON j.id=r.jurisdiction_id JOIN tax_rule_versions v ON v.tax_rule_id=r.id
		WHERE j.code=$1 AND j.enabled=TRUE AND r.transaction_type=$2 AND r.tax_basis='underlying_service' AND v.active=TRUE AND r.valid_from<=CURRENT_DATE AND (r.valid_to IS NULL OR r.valid_to>=CURRENT_DATE)
		ORDER BY v.version DESC LIMIT 1`, jurisdiction, transactionType).Scan(&versionID, &basis, &rate, &raw, &rounding, &validFrom)
	if errorsNotFound(err) {
		return []taxpkg.AppliedComponent{}, 0, "", 0, nil
	}
	if err != nil {
		return nil, 0, "", 0, err
	}
	_ = basis
	_ = rate
	_ = validFrom
	var configured []taxpkg.Component
	if err := json.Unmarshal(raw, &configured); err != nil {
		return nil, 0, "", 0, fmt.Errorf("invalid configured tax components: %w", err)
	}
	var totalTaxable int64
	result := map[string]taxpkg.AppliedComponent{}
	for _, item := range items {
		if !item.Taxable {
			continue
		}
		lineAmount := item.Quantity * item.UnitAmount
		if totalTaxable > math.MaxInt64-lineAmount {
			return nil, 0, "", 0, fmt.Errorf("taxable amount exceeds supported range")
		}
		totalTaxable += lineAmount
		applied, _, err := taxpkg.Calculate(lineAmount, configured, rounding)
		if err != nil {
			return nil, 0, "", 0, err
		}
		for _, component := range applied {
			current := result[component.Code]
			if current.Code == "" {
				current = component
			} else {
				current.Amount += component.Amount
			}
			result[component.Code] = current
		}
	}
	out := make([]taxpkg.AppliedComponent, 0, len(result))
	var total int64
	for _, component := range result {
		if total > math.MaxInt64-component.Amount {
			return nil, 0, "", 0, fmt.Errorf("tax amount exceeds supported range")
		}
		total += component.Amount
		out = append(out, component)
	}
	return out, total, versionID, totalTaxable, nil
}

func (s *Service) Get(ctx context.Context, userID, invoiceID string, operations bool) (Invoice, []byte, error) {
	var item Invoice
	var supplierRaw, recipientRaw, document []byte
	err := s.db.QueryRow(ctx, `SELECT i.id::text,i.invoice_number,i.jurisdiction_code,i.currency,i.issue_date::text,i.status,i.subtotal,i.fee_amount,i.tax_amount,i.total_amount,i.paid_amount,i.supplier_snapshot,i.recipient_snapshot,d.document_bytes
		FROM invoices i JOIN invoice_documents d ON d.invoice_id=i.id
		WHERE i.id=$1::uuid AND ($2::boolean OR EXISTS(SELECT 1 FROM business_members bm WHERE bm.business_id=(SELECT business_id FROM accounts WHERE id=i.account_id) AND bm.user_id=$3::uuid))`, invoiceID, operations, userID).
		Scan(&item.ID, &item.Number, &item.Jurisdiction, &item.Currency, &item.IssueDate, &item.Status, &item.Subtotal, &item.Fees, &item.Tax, &item.Total, &item.Paid, &supplierRaw, &recipientRaw, &document)
	if errorsNotFound(err) {
		return Invoice{}, nil, fmt.Errorf("invoice not found")
	}
	if err != nil {
		return Invoice{}, nil, err
	}
	if err := json.Unmarshal(supplierRaw, &item.Supplier); err != nil {
		return Invoice{}, nil, err
	}
	if err := json.Unmarshal(recipientRaw, &item.Recipient); err != nil {
		return Invoice{}, nil, err
	}
	item.Balance = item.Total - item.Paid
	item.AmountWords = amountInWords(item.Total, item.Currency)
	lines, err := s.db.Query(ctx, `SELECT description,quantity,unit_amount,COALESCE(hsn_sac,''),taxable FROM invoice_items WHERE invoice_id=$1::uuid ORDER BY created_at`, invoiceID)
	if err != nil {
		return Invoice{}, nil, err
	}
	for lines.Next() {
		var line ItemInput
		if err := lines.Scan(&line.Description, &line.Quantity, &line.UnitAmount, &line.HSNSAC, &line.Taxable); err != nil {
			lines.Close()
			return Invoice{}, nil, err
		}
		item.Items = append(item.Items, line)
	}
	if err := lines.Err(); err != nil {
		lines.Close()
		return Invoice{}, nil, err
	}
	lines.Close()
	components, err := s.db.Query(ctx, `SELECT component_code,label,rate_basis_points,amount FROM invoice_tax_components WHERE invoice_id=$1::uuid ORDER BY component_code`, invoiceID)
	if err != nil {
		return Invoice{}, nil, err
	}
	for components.Next() {
		var c taxpkg.AppliedComponent
		if err := components.Scan(&c.Code, &c.Label, &c.RateBasisPoints, &c.Amount); err != nil {
			components.Close()
			return Invoice{}, nil, err
		}
		item.TaxComponents = append(item.TaxComponents, c)
	}
	if err := components.Err(); err != nil {
		components.Close()
		return Invoice{}, nil, err
	}
	components.Close()
	return item, document, nil
}

func (s *Service) List(ctx context.Context, userID, accountID string) ([]Invoice, error) {
	rows, err := s.db.Query(ctx, `SELECT i.id::text,i.invoice_number,i.jurisdiction_code,i.currency,i.issue_date::text,i.status,i.subtotal,i.fee_amount,i.tax_amount,i.total_amount,i.paid_amount,i.supplier_snapshot,i.recipient_snapshot
		FROM invoices i JOIN accounts a ON a.id=i.account_id JOIN business_members bm ON bm.business_id=a.business_id WHERE bm.user_id=$1::uuid AND bm.role='owner' AND ($2='' OR i.account_id=$2::uuid) ORDER BY i.issue_date DESC LIMIT 200`, userID, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Invoice{}
	for rows.Next() {
		var item Invoice
		var supplier, recipient []byte
		if err := rows.Scan(&item.ID, &item.Number, &item.Jurisdiction, &item.Currency, &item.IssueDate, &item.Status, &item.Subtotal, &item.Fees, &item.Tax, &item.Total, &item.Paid, &supplier, &recipient); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(supplier, &item.Supplier); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(recipient, &item.Recipient); err != nil {
			return nil, err
		}
		item.Balance = item.Total - item.Paid
		item.AmountWords = amountInWords(item.Total, item.Currency)
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Service) CreateAdjustment(ctx context.Context, userID, invoiceID, kind string, amount int64, reason string, operations bool) (string, error) {
	if kind != "credit_note" && kind != "debit_note" {
		return "", fmt.Errorf("invalid adjustment type")
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var allowed bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM invoices i JOIN accounts a ON a.id=i.account_id JOIN business_members bm ON bm.business_id=a.business_id WHERE i.id=$1::uuid AND ($3::boolean OR bm.user_id=$2::uuid))`, invoiceID, userID, operations).Scan(&allowed); err != nil {
		return "", err
	}
	if !allowed {
		return "", errNotAuthorized
	}
	number, err := invoiceNumber()
	if err != nil {
		return "", err
	}
	number = "ADJ-" + number
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO invoice_adjustments(invoice_id,adjustment_type,document_number,amount,reason,issued_by) VALUES($1::uuid,$2,$3,$4,$5,$6::uuid) RETURNING id::text`, invoiceID, kind, number, amount, strings.TrimSpace(reason), userID).Scan(&id)
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_logs(actor_user_id,action,entity_type,entity_id,details) VALUES($1::uuid,$2,'invoice_adjustment',$3,jsonb_build_object('reason',$4,'amount_cents',$5))`, userID, kind, id, strings.TrimSpace(reason), amount); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return id, nil
}

func renderPDF(invoice Invoice) ([]byte, error) {
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(18, 18, 18)
	pdf.AddPage()
	pdf.SetFont("Arial", "B", 19)
	pdf.SetTextColor(23, 77, 53)
	pdf.CellFormat(110, 11, "LEDGERLY · INVOICE", "", 0, "L", false, 0, "")
	pdf.SetFont("Arial", "B", 12)
	pdf.SetTextColor(30, 45, 36)
	pdf.CellFormat(60, 11, ascii(invoice.Number), "", 1, "R", false, 0, "")
	pdf.SetDrawColor(219, 229, 221)
	pdf.Line(18, 33, 192, 33)
	pdf.Ln(8)
	pdf.SetFont("Arial", "B", 10)
	pdf.CellFormat(85, 7, "SUPPLIER", "", 0, "L", false, 0, "")
	pdf.CellFormat(85, 7, "RECIPIENT", "", 1, "L", false, 0, "")
	pdf.SetFont("Arial", "", 9)
	pdf.MultiCell(85, 5, snapshotLines(invoice.Supplier), "", "L", false)
	y := pdf.GetY()
	pdf.SetXY(105, 48)
	pdf.MultiCell(85, 5, snapshotLines(invoice.Recipient), "", "L", false)
	if pdf.GetY() < y {
		pdf.SetY(y)
	}
	pdf.Ln(7)
	pdf.SetFont("Arial", "", 9)
	pdf.CellFormat(87, 6, "Invoice date: "+invoice.IssueDate, "", 0, "L", false, 0, "")
	pdf.CellFormat(87, 6, "Jurisdiction: "+ascii(invoice.Jurisdiction), "", 1, "L", false, 0, "")
	pdf.CellFormat(87, 6, "Payment reference: "+ascii(invoice.PaymentReference), "", 0, "L", false, 0, "")
	pdf.CellFormat(87, 6, "Settlement reference: "+ascii(invoice.SettlementReference), "", 1, "L", false, 0, "")
	pdf.Ln(8)
	pdf.SetFillColor(239, 245, 240)
	pdf.SetFont("Arial", "B", 9)
	pdf.CellFormat(80, 8, "Description", "B", 0, "L", true, 0, "")
	pdf.CellFormat(35, 8, "HSN/SAC", "B", 0, "L", true, 0, "")
	pdf.CellFormat(20, 8, "Qty", "B", 0, "R", true, 0, "")
	pdf.CellFormat(30, 8, "Unit amount", "B", 0, "R", true, 0, "")
	pdf.CellFormat(20, 8, "Total", "B", 1, "R", true, 0, "")
	pdf.SetFont("Arial", "", 9)
	for _, line := range invoice.Items {
		lineTotal := line.Quantity * line.UnitAmount
		pdf.CellFormat(80, 8, ascii(line.Description), "B", 0, "L", false, 0, "")
		pdf.CellFormat(35, 8, ascii(line.HSNSAC), "B", 0, "L", false, 0, "")
		pdf.CellFormat(20, 8, fmt.Sprint(line.Quantity), "B", 0, "R", false, 0, "")
		pdf.CellFormat(30, 8, formatMoney(line.UnitAmount, invoice.Currency), "B", 0, "R", false, 0, "")
		pdf.CellFormat(20, 8, formatMoney(lineTotal, invoice.Currency), "B", 1, "R", false, 0, "")
	}
	pdf.Ln(6)
	pdf.SetFont("Arial", "", 9)
	for _, component := range invoice.TaxComponents {
		pdf.CellFormat(130, 6, ascii(component.Label), "", 0, "R", false, 0, "")
		pdf.CellFormat(55, 6, formatMoney(component.Amount, invoice.Currency), "", 1, "R", false, 0, "")
	}
	pdf.SetFont("Arial", "B", 10)
	pdf.CellFormat(130, 8, "Subtotal", "", 0, "R", false, 0, "")
	pdf.CellFormat(55, 8, formatMoney(invoice.Subtotal, invoice.Currency), "", 1, "R", false, 0, "")
	pdf.CellFormat(130, 8, "Total tax", "", 0, "R", false, 0, "")
	pdf.CellFormat(55, 8, formatMoney(invoice.Tax, invoice.Currency), "", 1, "R", false, 0, "")
	pdf.SetTextColor(23, 77, 53)
	pdf.CellFormat(130, 10, "Grand total", "T", 0, "R", false, 0, "")
	pdf.CellFormat(55, 10, formatMoney(invoice.Total, invoice.Currency), "T", 1, "R", false, 0, "")
	pdf.SetTextColor(30, 45, 36)
	pdf.SetFont("Arial", "", 9)
	pdf.Ln(4)
	pdf.MultiCell(0, 5, "Amount in words: "+invoice.AmountWords, "", "L", false)
	pdf.MultiCell(0, 5, "Payment status: "+ascii(invoice.Status), "", "L", false)
	pdf.MultiCell(0, 5, "Reverse charge: "+fmt.Sprint(invoice.ReverseCharge), "", "L", false)
	if invoice.Signatory != "" {
		pdf.Ln(8)
		pdf.CellFormat(0, 6, "Authorized signatory: "+ascii(invoice.Signatory), "", 1, "R", false, 0, "")
	}
	pdf.SetY(-18)
	pdf.SetFont("Arial", "I", 8)
	pdf.SetTextColor(110, 125, 115)
	pdf.CellFormat(0, 7, "Ledgerly is a financial operations simulation. Tax fields reflect configured rules supplied by the operator.", "", 0, "C", false, 0, "")
	var buffer bytes.Buffer
	if err := pdf.Output(&buffer); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func snapshotLines(data map[string]any) string {
	keys := []string{"legal_name", "business_name", "registered_address", "billing_address", "gstin"}
	lines := []string{}
	for _, key := range keys {
		if value, ok := data[key].(string); ok && value != "" {
			lines = append(lines, ascii(value))
		}
	}
	return strings.Join(lines, "\n")
}

func formatMoney(amount int64, currency string) string {
	return fmt.Sprintf("%s %d.%02d", currency, amount/100, amount%100)
}

func ascii(value string) string {
	return strings.Map(func(r rune) rune {
		if r > 255 {
			return '?'
		}
		return r
	}, value)
}

func invoiceNumber() (string, error) {
	var random [6]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return "INV-" + time.Now().UTC().Format("20060102") + "-" + strings.ToUpper(hex.EncodeToString(random[:])), nil
}

func errorsNotFound(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

func amountInWords(amount int64, currency string) string {
	return fmt.Sprintf("%d major units and %02d minor units %s", amount/100, amount%100, currency)
}
