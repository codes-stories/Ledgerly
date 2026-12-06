// Package flow builds read-only financial flow graphs from persisted payment,
// settlement, return, tax, fee and ledger relationships. The same data powers
// the business owner, receiver and operations visualizations; only the data
// visibility scope differs. Nodes never carry actionable capabilities.
package flow

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Node kinds, symbols and tones follow the documented visualization legend.
const (
	KindAccount    = "account"
	KindPayment    = "payment"
	KindSettlement = "settlement"
	KindReturn     = "return"
	KindTax        = "tax"
	KindFee        = "fee"
	KindFunding    = "funding"
	KindPending    = "pending"
	KindJournal    = "journal"
	KindFinal      = "final"
	KindUser       = "user"
)

// Node is one visual element of a flow graph. Every node is traceable to a
// persisted record through EntityType and EntityID.
type Node struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"`
	Label        string `json:"label"`
	Sublabel     string `json:"sublabel,omitempty"`
	Amount       int64  `json:"amount_cents,omitempty"`
	Currency     string `json:"currency,omitempty"`
	Direction    string `json:"direction,omitempty"`
	Symbol       string `json:"symbol"`
	Tone         string `json:"tone"`
	Status       string `json:"status,omitempty"`
	Reference    string `json:"reference,omitempty"`
	EntityType   string `json:"entity_type,omitempty"`
	EntityID     string `json:"entity_id,omitempty"`
	Timestamp    string `json:"timestamp,omitempty"`
	Counterparty string `json:"counterparty,omitempty"`
}

// Edge connects two nodes and carries direction, amount and legend metadata.
type Edge struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	To        string `json:"to"`
	Kind      string `json:"kind"`
	Label     string `json:"label"`
	Amount    int64  `json:"amount_cents,omitempty"`
	Currency  string `json:"currency,omitempty"`
	Direction string `json:"direction,omitempty"`
	Symbol    string `json:"symbol"`
	Tone      string `json:"tone"`
}

// Totals are computed from the same rows that produce the nodes.
type Totals struct {
	IncomingCents    int64 `json:"incoming_cents"`
	OutgoingCents    int64 `json:"outgoing_cents"`
	SettledCents     int64 `json:"settled_cents"`
	ReturnedOutCents int64 `json:"returned_out_cents"`
	ReturnedInCents  int64 `json:"returned_in_cents"`
	FeeCents         int64 `json:"fee_cents"`
	TaxCents         int64 `json:"tax_cents"`
	UnsettledCents   int64 `json:"unsettled_cents"`
	PendingCents     int64 `json:"pending_cents"`
}

// Graph is the payload returned by every financial flow endpoint.
type Graph struct {
	RootID      string    `json:"root_id"`
	Title       string    `json:"title"`
	Scope       string    `json:"scope"`
	Nodes       []Node    `json:"nodes"`
	Edges       []Edge    `json:"edges"`
	Totals      Totals    `json:"totals"`
	Notice      string    `json:"notice"`
	GeneratedAt time.Time `json:"generated_at"`
}

// ErrNotFound reports a missing or out-of-scope record.
var ErrNotFound = errors.New("financial flow record not found")

type Service struct{ db *pgxpool.Pool }

func New(db *pgxpool.Pool) *Service { return &Service{db: db} }

func maskAccount(number string) string {
	number = strings.TrimSpace(number)
	if len(number) <= 4 {
		return "••••"
	}
	return "•••• " + number[len(number)-4:]
}

func stamp(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

type graphBuilder struct {
	nodes  map[string]Node
	edges  map[string]Edge
	totals Totals
}

func newGraphBuilder() *graphBuilder {
	return &graphBuilder{nodes: map[string]Node{}, edges: map[string]Edge{}}
}

func (b *graphBuilder) node(n Node) {
	if _, exists := b.nodes[n.ID]; !exists {
		b.nodes[n.ID] = n
	}
}

func (b *graphBuilder) edge(e Edge) {
	if _, exists := b.edges[e.ID]; !exists {
		b.edges[e.ID] = e
	}
}

func (b *graphBuilder) graph(rootID, title, scope string) Graph {
	out := Graph{RootID: rootID, Title: title, Scope: scope, Totals: b.totals, GeneratedAt: time.Now().UTC(),
		Notice: "Read-only visualization generated from persisted payment, settlement and ledger records. Every node maps to a stored transaction reference."}
	out.Nodes = make([]Node, 0, len(b.nodes))
	out.Edges = make([]Edge, 0, len(b.edges))
	for _, n := range b.nodes {
		out.Nodes = append(out.Nodes, n)
	}
	for _, e := range b.edges {
		out.Edges = append(out.Edges, e)
	}
	return out
}

type paymentRow struct {
	id, reference, counterparty, status, currency string
	amount, settled, returned                     int64
	createdAt                                     time.Time
	completedAt                                   *time.Time
	counterpartyBusiness                          string
}

// AccountGraph builds the account-level flow tree for one account. The caller
// must have already verified ownership (owner) or operations access.
func (s *Service) AccountGraph(ctx context.Context, accountID string) (Graph, error) {
	var accountNumber, currency, businessName string
	err := s.db.QueryRow(ctx, `SELECT a.account_number,a.currency,COALESCE(b.display_name,'')
		FROM accounts a JOIN businesses b ON b.id=a.business_id WHERE a.id=$1::uuid`, accountID).
		Scan(&accountNumber, &currency, &businessName)
	if errors.Is(err, pgx.ErrNoRows) {
		return Graph{}, ErrNotFound
	}
	if err != nil {
		return Graph{}, err
	}
	b := newGraphBuilder()
	rootID := "acct:" + accountID
	b.node(Node{ID: rootID, Kind: KindAccount, Label: maskAccount(accountNumber), Sublabel: businessName,
		Currency: currency, Symbol: "⇄", Tone: "blue", EntityType: "account", EntityID: accountID})

	if err := s.appendPaymentFlows(ctx, b, accountID); err != nil {
		return Graph{}, err
	}
	if err := s.appendFundingFlows(ctx, b, accountID); err != nil {
		return Graph{}, err
	}
	return b.graph(rootID, "Financial flow · "+maskAccount(accountNumber), "account"), nil
}

// UserGraph builds a combined flow tree across every account of a user. Used by
// the operations user explorer; the same builder output backs owner views.
func (s *Service) UserGraph(ctx context.Context, userID string) (Graph, error) {
	var fullName, email string
	err := s.db.QueryRow(ctx, `SELECT full_name,email FROM users WHERE id=$1::uuid`, userID).Scan(&fullName, &email)
	if errors.Is(err, pgx.ErrNoRows) {
		return Graph{}, ErrNotFound
	}
	if err != nil {
		return Graph{}, err
	}
	rows, err := s.db.Query(ctx, `SELECT a.id::text FROM accounts a
		JOIN business_members bm ON bm.business_id=a.business_id AND bm.user_id=$1::uuid AND bm.role='owner'
		ORDER BY a.created_at`, userID)
	if err != nil {
		return Graph{}, err
	}
	defer rows.Close()
	accounts := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return Graph{}, err
		}
		accounts = append(accounts, id)
	}
	if err := rows.Err(); err != nil {
		return Graph{}, err
	}
	b := newGraphBuilder()
	rootID := "user:" + userID
	b.node(Node{ID: rootID, Kind: KindUser, Label: fullName, Sublabel: email, Symbol: "⇄", Tone: "blue",
		EntityType: "user", EntityID: userID})
	for _, accountID := range accounts {
		var accountNumber, currency, business string
		if err := s.db.QueryRow(ctx, `SELECT a.account_number,a.currency,COALESCE(b.display_name,'')
			FROM accounts a JOIN businesses b ON b.id=a.business_id WHERE a.id=$1::uuid`, accountID).
			Scan(&accountNumber, &currency, &business); err != nil {
			return Graph{}, err
		}
		acctID := "acct:" + accountID
		b.node(Node{ID: acctID, Kind: KindAccount, Label: maskAccount(accountNumber), Sublabel: business,
			Currency: currency, Symbol: "⇄", Tone: "blue", EntityType: "account", EntityID: accountID})
		b.edge(Edge{ID: rootID + "->" + acctID, From: rootID, To: acctID, Kind: "owns_account", Label: "Account " + maskAccount(accountNumber),
			Symbol: "⇄", Tone: "blue", Direction: "internal"})
		if err := s.appendPaymentFlows(ctx, b, accountID); err != nil {
			return Graph{}, err
		}
		if err := s.appendFundingFlows(ctx, b, accountID); err != nil {
			return Graph{}, err
		}
	}
	return b.graph(rootID, "Financial flow · "+fullName, "user"), nil
}

func (s *Service) appendPaymentFlows(ctx context.Context, b *graphBuilder, accountID string) error {
	rootID := "acct:" + accountID
	outgoing, err := s.loadPayments(ctx, `SELECT p.id::text,p.reference,COALESCE(p.recipient_name,''),p.amount,p.settled_amount,p.returned_amount,p.currency,p.status,p.created_at,p.completed_at,
		COALESCE(biz.display_name,'')
		FROM payments p
		LEFT JOIN accounts ra ON ra.id=p.receiver_account_id
		LEFT JOIN businesses biz ON biz.id=ra.business_id
		WHERE p.account_id=$1::uuid AND p.status IN ('completed','pending','processing')
		ORDER BY p.created_at`, accountID)
	if err != nil {
		return err
	}
	incoming, err := s.loadPayments(ctx, `SELECT p.id::text,p.reference,COALESCE(u.full_name,''),p.amount,p.settled_amount,p.returned_amount,p.currency,p.status,p.created_at,p.completed_at,
		COALESCE(biz.display_name,'')
		FROM payments p
		LEFT JOIN users u ON u.id=p.initiated_by
		LEFT JOIN accounts sa ON sa.id=p.account_id
		LEFT JOIN businesses biz ON biz.id=sa.business_id
		WHERE p.receiver_account_id=$1::uuid AND p.status='completed'
		ORDER BY p.created_at`, accountID)
	if err != nil {
		return err
	}
	partyIDs := map[string]bool{}
	for _, payment := range outgoing {
		partyIDs[payment.id] = true
	}
	for _, payment := range incoming {
		partyIDs[payment.id] = true
	}
	settlements, returns, taxes, fees, err := s.loadPaymentChildren(ctx, partyIDs)
	if err != nil {
		return err
	}

	for _, payment := range incoming {
		payID := "pay:" + payment.id
		senderLabel := payment.counterparty
		if payment.counterpartyBusiness != "" && payment.counterpartyBusiness != payment.counterparty {
			senderLabel = payment.counterparty + " · " + payment.counterpartyBusiness
		}
		b.node(Node{ID: payID, Kind: KindPayment, Label: fmt.Sprintf("Received %s from %s", money(payment.amount, payment.currency), senderLabel),
			Amount: payment.amount, Currency: payment.currency, Direction: "in", Symbol: "↑", Tone: "green",
			Status: payment.status, Reference: payment.reference, EntityType: "payment", EntityID: payment.id,
			Timestamp: stamp(&payment.createdAt), Counterparty: senderLabel})
		b.edge(Edge{ID: rootID + "->" + payID, From: rootID, To: payID, Kind: "incoming_payment",
			Label: "Incoming payment", Amount: payment.amount, Currency: payment.currency, Direction: "in", Symbol: "↑", Tone: "green"})
		b.totals.IncomingCents += payment.amount
		b.totals.UnsettledCents += payment.amount - payment.settled - payment.returned
		s.appendChildren(b, payID, payment, settlements[payment.id], returns[payment.id], taxes, fees, true, senderLabel)
	}

	for _, payment := range outgoing {
		payID := "pay:" + payment.id
		kind, tone, symbol := KindPayment, "red", "↓"
		label := fmt.Sprintf("Sent %s to %s", money(payment.amount, payment.currency), payment.counterparty)
		direction := "out"
		if payment.status != "completed" {
			kind, tone, symbol = KindPending, "grey", "◷"
			label = fmt.Sprintf("Pending payment of %s to %s", money(payment.amount, payment.currency), payment.counterparty)
			b.totals.PendingCents += payment.amount
		} else {
			b.totals.OutgoingCents += payment.amount
		}
		b.node(Node{ID: payID, Kind: kind, Label: label, Amount: payment.amount, Currency: payment.currency,
			Direction: direction, Symbol: symbol, Tone: tone, Status: payment.status, Reference: payment.reference,
			EntityType: "payment", EntityID: payment.id, Timestamp: stamp(&payment.createdAt), Counterparty: payment.counterparty})
		edgeTone, edgeSymbol := tone, symbol
		if kind == KindPending {
			edgeTone, edgeSymbol = "grey", "◷"
		}
		b.edge(Edge{ID: rootID + "->" + payID, From: rootID, To: payID, Kind: "outgoing_payment",
			Label: "Outgoing payment", Amount: payment.amount, Currency: payment.currency, Direction: direction, Symbol: edgeSymbol, Tone: edgeTone})
		if payment.status == "completed" {
			s.appendChildren(b, payID, payment, settlements[payment.id], returns[payment.id], taxes, fees, false, payment.counterparty)
		}
	}
	return nil
}

func (s *Service) appendChildren(b *graphBuilder, payID string, payment paymentRow, sets []settlementChild, rets []returnChild, taxes, fees map[string][]componentChild, incoming bool, counterparty string) {
	for _, settlement := range sets {
		setID := "set:" + settlement.id
		b.node(Node{ID: setID, Kind: KindSettlement, Label: fmt.Sprintf("Settled %s", money(settlement.amount, settlement.currency)),
			Amount: settlement.amount, Currency: settlement.currency, Direction: "internal", Symbol: "✓", Tone: "purple",
			Status: "completed", Reference: settlement.reference, EntityType: "settlement", EntityID: settlement.id,
			Timestamp: stamp(&settlement.createdAt), Counterparty: counterparty})
		b.edge(Edge{ID: payID + "->" + setID, From: payID, To: setID, Kind: "settlement_allocation",
			Label: "Settlement allocation (retained by receiver)", Amount: settlement.amount, Currency: settlement.currency,
			Direction: "internal", Symbol: "✓", Tone: "purple"})
		b.totals.SettledCents += settlement.amount
		for _, component := range taxes[settlement.id] {
			nodeID := fmt.Sprintf("tax:%s:%s", settlement.id, component.code)
			b.node(Node{ID: nodeID, Kind: KindTax, Label: fmt.Sprintf("Tax %s · %s", component.label, money(component.amount, component.currency)),
				Amount: component.amount, Currency: component.currency, Symbol: "%", Tone: "amber",
				EntityType: "settlement", EntityID: settlement.id, Reference: settlement.reference})
			b.edge(Edge{ID: setID + "->" + nodeID, From: setID, To: nodeID, Kind: "tax", Label: "Applicable tax",
				Amount: component.amount, Currency: component.currency, Symbol: "%", Tone: "amber"})
			b.totals.TaxCents += component.amount
		}
		for _, component := range fees[settlement.id] {
			nodeID := fmt.Sprintf("fee:%s:%s", settlement.id, component.code)
			b.node(Node{ID: nodeID, Kind: KindFee, Label: fmt.Sprintf("Fee %s · %s", component.label, money(component.amount, component.currency)),
				Amount: component.amount, Currency: component.currency, Symbol: "$", Tone: "yellow",
				EntityType: "settlement", EntityID: settlement.id, Reference: settlement.reference})
			b.edge(Edge{ID: setID + "->" + nodeID, From: setID, To: nodeID, Kind: "fee", Label: "Applicable fee",
				Amount: component.amount, Currency: component.currency, Symbol: "$", Tone: "yellow"})
			b.totals.FeeCents += component.amount
		}
	}
	for _, ret := range rets {
		retID := "ret:" + ret.id
		label := fmt.Sprintf("Returned %s to %s", money(ret.amount, ret.currency), counterparty)
		direction := "out"
		tone, symbol := "orange", "↩"
		if !incoming {
			direction = "in"
			label = fmt.Sprintf("Returned %s to you by %s", money(ret.amount, ret.currency), counterparty)
		}
		b.node(Node{ID: retID, Kind: KindReturn, Label: label, Amount: ret.amount, Currency: ret.currency,
			Direction: direction, Symbol: symbol, Tone: tone, Reference: ret.reference, EntityType: "payment_return",
			EntityID: ret.id, Timestamp: stamp(&ret.createdAt), Counterparty: counterparty})
		b.edge(Edge{ID: payID + "->" + retID, From: payID, To: retID, Kind: "return_to_sender",
			Label: "Return to sender", Amount: ret.amount, Currency: ret.currency, Direction: direction, Symbol: symbol, Tone: tone})
		if incoming {
			b.totals.ReturnedOutCents += ret.amount
		} else {
			b.totals.ReturnedInCents += ret.amount
		}
	}
	if incoming && payment.amount-payment.settled-payment.returned > 0 {
		remaining := payment.amount - payment.settled - payment.returned
		pendingID := "pend:" + payment.id
		b.node(Node{ID: pendingID, Kind: KindPending, Label: fmt.Sprintf("Unsettled %s", money(remaining, payment.currency)),
			Amount: remaining, Currency: payment.currency, Symbol: "◷", Tone: "grey", Status: payment.status,
			EntityType: "payment", EntityID: payment.id, Reference: payment.reference})
		b.edge(Edge{ID: payID + "->" + pendingID, From: payID, To: pendingID, Kind: "unsettled",
			Label: "Remaining unsettled balance", Amount: remaining, Currency: payment.currency, Symbol: "◷", Tone: "grey"})
	}
}

func (s *Service) appendFundingFlows(ctx context.Context, b *graphBuilder, accountID string) error {
	rows, err := s.db.Query(ctx, `SELECT jt.id::text,jt.reference,jt.description,COALESCE(SUM(je.amount),0)::bigint,jt.created_at
		FROM journal_transactions jt
		JOIN journal_entries je ON je.journal_transaction_id=jt.id
		JOIN ledger_accounts la ON la.id=je.ledger_account_id
		WHERE la.account_id=$1::uuid AND jt.transaction_type='account_funding' AND jt.status='posted'
		GROUP BY jt.id ORDER BY jt.created_at`, accountID)
	if err != nil {
		return err
	}
	defer rows.Close()
	rootID := "acct:" + accountID
	for rows.Next() {
		var id, reference, description string
		var amount int64
		var createdAt time.Time
		if err := rows.Scan(&id, &reference, &description, &amount, &createdAt); err != nil {
			return err
		}
		nodeID := "jrn:" + id
		b.node(Node{ID: nodeID, Kind: KindFunding, Label: fmt.Sprintf("Account funding %s", money(amount, "USD")),
			Amount: amount, Currency: "USD", Direction: "in", Symbol: "↑", Tone: "green", Status: "posted",
			Reference: reference, EntityType: "journal_transaction", EntityID: id, Timestamp: stamp(&createdAt),
			Sublabel: description})
		b.edge(Edge{ID: rootID + "->" + nodeID, From: rootID, To: nodeID, Kind: "funding", Label: "Account funding",
			Amount: amount, Currency: "USD", Direction: "in", Symbol: "↑", Tone: "green"})
	}
	return rows.Err()
}

// PaymentGraph builds the transaction-level diagram for one payment: original
// transfer, settlement allocation, return to sender and the final result.
func (s *Service) PaymentGraph(ctx context.Context, paymentID string) (Graph, error) {
	var senderAccount, receiverAccount *string
	var reference, status, currency, recipientName string
	var amount, settled, returned int64
	var createdAt time.Time
	err := s.db.QueryRow(ctx, `SELECT p.account_id::text,p.receiver_account_id::text,p.reference,p.status,p.currency,
		COALESCE(p.recipient_name,''),p.amount,p.settled_amount,p.returned_amount,p.created_at
		FROM payments p WHERE p.id=$1::uuid`, paymentID).
		Scan(&senderAccount, &receiverAccount, &reference, &status, &currency, &recipientName, &amount, &settled, &returned, &createdAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Graph{}, ErrNotFound
	}
	if err != nil {
		return Graph{}, err
	}
	b := newGraphBuilder()
	senderLabel, senderSub := "External sender", ""
	if senderAccount != nil {
		label, sub, err := s.accountLabel(ctx, *senderAccount)
		if err != nil {
			return Graph{}, err
		}
		senderLabel, senderSub = label, sub
	}
	senderID := "party:sender"
	b.node(Node{ID: senderID, Kind: KindAccount, Label: senderLabel, Sublabel: senderSub, Direction: "out",
		Symbol: "↓", Tone: "red", EntityType: "account", EntityID: deref(senderAccount)})

	payID := "pay:" + paymentID
	b.node(Node{ID: payID, Kind: KindPayment, Label: fmt.Sprintf("Payment: %s", money(amount, currency)),
		Amount: amount, Currency: currency, Symbol: "⇄", Tone: "blue", Status: status, Reference: reference,
		EntityType: "payment", EntityID: paymentID, Timestamp: stamp(&createdAt)})
	b.edge(Edge{ID: senderID + "->" + payID, From: senderID, To: payID, Kind: "payment", Label: "Payment",
		Amount: amount, Currency: currency, Direction: "out", Symbol: "↓", Tone: "red"})

	if receiverAccount == nil {
		receiverID := "party:receiver"
		b.node(Node{ID: receiverID, Kind: KindAccount, Label: recipientName, Sublabel: "External beneficiary",
			Direction: "in", Symbol: "↑", Tone: "green", EntityType: "account"})
		b.edge(Edge{ID: payID + "->" + receiverID, From: payID, To: receiverID, Kind: "payment_delivery",
			Label: "Delivered to beneficiary", Amount: amount, Currency: currency, Direction: "in", Symbol: "↑", Tone: "green"})
		b.totals.OutgoingCents += amount
		return b.graph(payID, "Transaction flow · "+reference, "payment"), nil
	}
	receiverLabel, receiverSub, err := s.accountLabel(ctx, *receiverAccount)
	if err != nil {
		return Graph{}, err
	}
	receiverID := "party:receiver"
	b.node(Node{ID: receiverID, Kind: KindAccount, Label: receiverLabel, Sublabel: receiverSub, Direction: "in",
		Symbol: "↑", Tone: "green", EntityType: "account", EntityID: *receiverAccount})
	b.edge(Edge{ID: payID + "->" + receiverID, From: payID, To: receiverID, Kind: "payment_delivery",
		Label: "Received", Amount: amount, Currency: currency, Direction: "in", Symbol: "↑", Tone: "green"})
	b.totals.IncomingCents += amount
	b.totals.OutgoingCents += amount

	settlements, returns, taxes, fees, err := s.loadPaymentChildren(ctx, map[string]bool{paymentID: true})
	if err != nil {
		return Graph{}, err
	}
	b.totals.SettledCents += sumSettlements(settlements[paymentID])
	finalID := "final:" + paymentID
	net := amount - returned
	for _, settlement := range settlements[paymentID] {
		setID := "set:" + settlement.id
		b.node(Node{ID: setID, Kind: KindSettlement, Label: fmt.Sprintf("Settlement allocation: %s", money(settlement.amount, settlement.currency)),
			Amount: settlement.amount, Currency: settlement.currency, Direction: "internal", Symbol: "✓", Tone: "purple",
			Reference: settlement.reference, EntityType: "settlement", EntityID: settlement.id, Timestamp: stamp(&settlement.createdAt),
			Sublabel: "Retained by receiver; not debited twice"})
		b.edge(Edge{ID: receiverID + "->" + setID, From: receiverID, To: setID, Kind: "settlement_allocation",
			Label: "Settlement allocation", Amount: settlement.amount, Currency: settlement.currency,
			Direction: "internal", Symbol: "✓", Tone: "purple"})
		for _, component := range taxes[settlement.id] {
			nodeID := fmt.Sprintf("tax:%s:%s", settlement.id, component.code)
			b.node(Node{ID: nodeID, Kind: KindTax, Label: fmt.Sprintf("Tax %s: %s", component.label, money(component.amount, component.currency)),
				Amount: component.amount, Currency: component.currency, Symbol: "%", Tone: "amber",
				EntityType: "settlement", EntityID: settlement.id})
			b.edge(Edge{ID: setID + "->" + nodeID, From: setID, To: nodeID, Kind: "tax", Label: "Tax",
				Amount: component.amount, Currency: component.currency, Symbol: "%", Tone: "amber"})
			b.totals.TaxCents += component.amount
		}
		for _, component := range fees[settlement.id] {
			nodeID := fmt.Sprintf("fee:%s:%s", settlement.id, component.code)
			b.node(Node{ID: nodeID, Kind: KindFee, Label: fmt.Sprintf("Fee %s: %s", component.label, money(component.amount, component.currency)),
				Amount: component.amount, Currency: component.currency, Symbol: "$", Tone: "yellow",
				EntityType: "settlement", EntityID: settlement.id})
			b.edge(Edge{ID: setID + "->" + nodeID, From: setID, To: nodeID, Kind: "fee", Label: "Fee",
				Amount: component.amount, Currency: component.currency, Symbol: "$", Tone: "yellow"})
			b.totals.FeeCents += component.amount
		}
		b.edge(Edge{ID: setID + "->" + finalID, From: setID, To: finalID, Kind: "final_result",
			Label: "Retained by receiver", Amount: settlement.amount, Currency: settlement.currency,
			Direction: "internal", Symbol: "✓", Tone: "purple"})
	}
	for _, ret := range returns[paymentID] {
		retID := "ret:" + ret.id
		b.node(Node{ID: retID, Kind: KindReturn, Label: fmt.Sprintf("Return to sender: %s", money(ret.amount, ret.currency)),
			Amount: ret.amount, Currency: ret.currency, Direction: "in", Symbol: "↩", Tone: "orange",
			Reference: ret.reference, EntityType: "payment_return", EntityID: ret.id, Timestamp: stamp(&ret.createdAt),
			Sublabel: "Compensating credit to the original sender"})
		b.edge(Edge{ID: receiverID + "->" + retID, From: receiverID, To: retID, Kind: "return_to_sender",
			Label: "Return to sender", Amount: ret.amount, Currency: ret.currency, Direction: "in", Symbol: "↩", Tone: "orange"})
		b.edge(Edge{ID: retID + "->" + senderID, From: retID, To: senderID, Kind: "return_credit",
			Label: "Returned to sender", Amount: ret.amount, Currency: ret.currency, Direction: "in", Symbol: "↩", Tone: "orange"})
		b.totals.ReturnedOutCents += ret.amount
		b.totals.ReturnedInCents += ret.amount
		b.edge(Edge{ID: retID + "->" + finalID, From: retID, To: finalID, Kind: "final_result",
			Label: "Sender net after return", Amount: ret.amount, Currency: ret.currency, Direction: "in", Symbol: "↩", Tone: "orange"})
	}
	if amount-settled-returned > 0 {
		remaining := amount - settled - returned
		pendingID := "pend:" + paymentID
		b.node(Node{ID: pendingID, Kind: KindPending, Label: fmt.Sprintf("Unsettled balance: %s", money(remaining, currency)),
			Amount: remaining, Currency: currency, Symbol: "◷", Tone: "grey", EntityType: "payment", EntityID: paymentID,
			Reference: reference})
		b.edge(Edge{ID: receiverID + "->" + pendingID, From: receiverID, To: pendingID, Kind: "unsettled",
			Label: "Remaining unsettled", Amount: remaining, Currency: currency, Symbol: "◷", Tone: "grey"})
		b.totals.UnsettledCents += remaining
	}
	b.node(Node{ID: finalID, Kind: KindFinal, Label: "Final accounting result",
		Sublabel: fmt.Sprintf("Sender net: %s · Receiver net: %s · Unsettled: %s", money(-net, currency), money(net, currency), money(amount-settled-returned, currency)),
		Symbol:   "✓", Tone: "purple", EntityType: "payment", EntityID: paymentID, Reference: reference})
	return b.graph(payID, "Transaction flow · "+reference, "payment"), nil
}

// TransactionGraph visualizes one journal transaction with its entries and any
// related payment, settlement, return or card record.
func (s *Service) TransactionGraph(ctx context.Context, journalID string) (Graph, error) {
	var reference, txType, description, status string
	var createdAt time.Time
	err := s.db.QueryRow(ctx, `SELECT reference,transaction_type,description,status,created_at FROM journal_transactions WHERE id=$1::uuid`, journalID).
		Scan(&reference, &txType, &description, &status, &createdAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Graph{}, ErrNotFound
	}
	if err != nil {
		return Graph{}, err
	}
	b := newGraphBuilder()
	jrnID := "jrn:" + journalID
	b.node(Node{ID: jrnID, Kind: KindJournal, Label: description, Sublabel: strings.ReplaceAll(txType, "_", " "),
		Status: status, Reference: reference, Symbol: "⇄", Tone: "blue", EntityType: "journal_transaction",
		EntityID: journalID, Timestamp: stamp(&createdAt)})

	entryRows, err := s.db.Query(ctx, `SELECT la.id::text,COALESCE(la.name,''),COALESCE(la.code,''),la.account_type,je.direction,je.amount,je.currency,COALESCE(a.account_number,'')
		FROM journal_entries je
		JOIN ledger_accounts la ON la.id=je.ledger_account_id
		LEFT JOIN accounts a ON a.id=la.account_id
		WHERE je.journal_transaction_id=$1::uuid ORDER BY je.id`, journalID)
	if err != nil {
		return Graph{}, err
	}
	defer entryRows.Close()
	for entryRows.Next() {
		var ledgerID, ledgerName, ledgerCode, accountType, direction, accountNumber, currency string
		var amount int64
		if err := entryRows.Scan(&ledgerID, &ledgerName, &ledgerCode, &accountType, &direction, &amount, &currency, &accountNumber); err != nil {
			return Graph{}, err
		}
		label := ledgerName
		if accountNumber != "" {
			label = maskAccount(accountNumber) + " · " + ledgerName
		} else if ledgerCode != "" {
			label = ledgerCode
		}
		nodeID := "ledger:" + ledgerID + ":" + direction
		symbol, tone := "↓", "red"
		if direction == "credit" {
			symbol, tone = "↑", "green"
		}
		b.node(Node{ID: nodeID, Kind: KindAccount, Label: label, Sublabel: accountType + " · " + direction,
			Amount: amount, Currency: currency, Direction: direction, Symbol: symbol, Tone: tone,
			EntityType: "ledger_account", EntityID: ledgerID})
		b.edge(Edge{ID: jrnID + "->" + nodeID, From: jrnID, To: nodeID, Kind: "ledger_entry",
			Label: direction, Amount: amount, Currency: currency, Direction: direction, Symbol: symbol, Tone: tone})
	}
	if err := entryRows.Err(); err != nil {
		return Graph{}, err
	}
	related, err := s.relatedRecords(ctx, journalID)
	if err != nil {
		return Graph{}, err
	}
	for _, item := range related {
		b.node(item.node)
		b.edge(Edge{ID: jrnID + "->" + item.node.ID, From: jrnID, To: item.node.ID, Kind: item.kind, Label: item.label,
			Amount: item.node.Amount, Currency: item.node.Currency, Direction: item.node.Direction,
			Symbol: item.node.Symbol, Tone: item.node.Tone})
	}
	return b.graph(jrnID, "Transaction flow · "+reference, "transaction"), nil
}

type relatedItem struct {
	node  Node
	kind  string
	label string
}

func (s *Service) relatedRecords(ctx context.Context, journalID string) ([]relatedItem, error) {
	out := []relatedItem{}
	rows, err := s.db.Query(ctx, `SELECT p.id::text,p.reference,p.amount,p.currency,p.status,p.created_at
		FROM payments p WHERE p.journal_transaction_id=$1::uuid OR p.return_journal_transaction_id=$1::uuid`, journalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, reference, currency, status string
		var amount int64
		var createdAt time.Time
		if err := rows.Scan(&id, &reference, &amount, &currency, &status, &createdAt); err != nil {
			return nil, err
		}
		out = append(out, relatedItem{
			node: Node{ID: "pay:" + id, Kind: KindPayment, Label: "Payment " + reference, Amount: amount,
				Currency: currency, Status: status, Reference: reference, Symbol: "⇄", Tone: "blue",
				EntityType: "payment", EntityID: id, Timestamp: stamp(&createdAt)},
			kind: "related_payment", label: "Related payment",
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	retRows, err := s.db.Query(ctx, `SELECT r.id::text,r.reference,r.amount,r.currency,r.created_at,p.id::text,p.reference
		FROM payment_returns r JOIN payments p ON p.id=r.payment_id WHERE r.journal_transaction_id=$1::uuid`, journalID)
	if err != nil {
		return nil, err
	}
	defer retRows.Close()
	for retRows.Next() {
		var id, reference, currency, paymentID, paymentReference string
		var amount int64
		var createdAt time.Time
		if err := retRows.Scan(&id, &reference, &amount, &currency, &createdAt, &paymentID, &paymentReference); err != nil {
			return nil, err
		}
		out = append(out, relatedItem{
			node: Node{ID: "ret:" + id, Kind: KindReturn, Label: "Return to sender " + reference, Amount: amount,
				Currency: currency, Reference: reference, Symbol: "↩", Tone: "orange", Direction: "in",
				EntityType: "payment_return", EntityID: id, Timestamp: stamp(&createdAt),
				Sublabel: "Related to payment " + paymentReference},
			kind: "related_return", label: "Related return",
		})
	}
	if err := retRows.Err(); err != nil {
		return nil, err
	}
	setRows, err := s.db.Query(ctx, `SELECT s.id::text,s.settlement_reference,s.settlement_amount,s.returned_amount,s.currency,s.created_at
		FROM settlements s WHERE s.return_journal_transaction_id=$1::uuid`, journalID)
	if err != nil {
		return nil, err
	}
	defer setRows.Close()
	for setRows.Next() {
		var id, reference, currency string
		var amount, returned int64
		var createdAt time.Time
		if err := setRows.Scan(&id, &reference, &amount, &returned, &currency, &createdAt); err != nil {
			return nil, err
		}
		out = append(out, relatedItem{
			node: Node{ID: "set:" + id, Kind: KindSettlement, Label: "Settlement " + reference, Amount: amount,
				Currency: currency, Reference: reference, Symbol: "✓", Tone: "purple", Direction: "internal",
				EntityType: "settlement", EntityID: id, Timestamp: stamp(&createdAt),
				Sublabel: fmt.Sprintf("Returned %s", money(returned, currency))},
			kind: "related_settlement", label: "Related settlement",
		})
	}
	if err := setRows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Service) accountLabel(ctx context.Context, accountID string) (string, string, error) {
	var number, business string
	err := s.db.QueryRow(ctx, `SELECT a.account_number,COALESCE(b.display_name,'')
		FROM accounts a JOIN businesses b ON b.id=a.business_id WHERE a.id=$1::uuid`, accountID).Scan(&number, &business)
	if errors.Is(err, pgx.ErrNoRows) {
		return "Unknown account", "", nil
	}
	if err != nil {
		return "", "", err
	}
	return maskAccount(number), business, nil
}

type settlementChild struct {
	id, reference, currency string
	amount                  int64
	createdAt               time.Time
}

type returnChild struct {
	id, reference, currency string
	amount                  int64
	createdAt               time.Time
}

type componentChild struct {
	code, label, currency string
	amount                int64
}

func (s *Service) loadPayments(ctx context.Context, query, accountID string) ([]paymentRow, error) {
	rows, err := s.db.Query(ctx, query, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []paymentRow{}
	for rows.Next() {
		var item paymentRow
		var completedAt *time.Time
		if err := rows.Scan(&item.id, &item.reference, &item.counterparty, &item.amount, &item.settled, &item.returned,
			&item.currency, &item.status, &item.createdAt, &completedAt, &item.counterpartyBusiness); err != nil {
			return nil, err
		}
		item.completedAt = completedAt
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Service) loadPaymentChildren(ctx context.Context, partyIDs map[string]bool) (map[string][]settlementChild, map[string][]returnChild, map[string][]componentChild, map[string][]componentChild, error) {
	settlements := map[string][]settlementChild{}
	returns := map[string][]returnChild{}
	taxes := map[string][]componentChild{}
	fees := map[string][]componentChild{}
	if len(partyIDs) == 0 {
		return settlements, returns, taxes, fees, nil
	}
	ids := make([]string, 0, len(partyIDs))
	for id := range partyIDs {
		ids = append(ids, id)
	}
	setRows, err := s.db.Query(ctx, `SELECT id::text,payment_id::text,settlement_reference,settlement_amount,currency,created_at
		FROM settlements WHERE payment_id = ANY($1::uuid[]) ORDER BY created_at`, ids)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	defer setRows.Close()
	for setRows.Next() {
		var item settlementChild
		var paymentID string
		if err := setRows.Scan(&item.id, &paymentID, &item.reference, &item.amount, &item.currency, &item.createdAt); err != nil {
			return nil, nil, nil, nil, err
		}
		settlements[paymentID] = append(settlements[paymentID], item)
	}
	if err := setRows.Err(); err != nil {
		return nil, nil, nil, nil, err
	}
	retRows, err := s.db.Query(ctx, `SELECT id::text,payment_id::text,reference,amount,currency,created_at
		FROM payment_returns WHERE payment_id = ANY($1::uuid[]) ORDER BY created_at`, ids)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	defer retRows.Close()
	for retRows.Next() {
		var item returnChild
		var paymentID string
		if err := retRows.Scan(&item.id, &paymentID, &item.reference, &item.amount, &item.currency, &item.createdAt); err != nil {
			return nil, nil, nil, nil, err
		}
		returns[paymentID] = append(returns[paymentID], item)
	}
	if err := retRows.Err(); err != nil {
		return nil, nil, nil, nil, err
	}
	taxRows, err := s.db.Query(ctx, `SELECT st.id::text,tc.component_code,tc.label,tc.amount,tc.currency
		FROM transaction_tax_components tc JOIN settlements st ON st.id=tc.settlement_id
		WHERE st.payment_id = ANY($1::uuid[]) ORDER BY tc.created_at`, ids)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	defer taxRows.Close()
	for taxRows.Next() {
		var settlementID string
		var item componentChild
		if err := taxRows.Scan(&settlementID, &item.code, &item.label, &item.amount, &item.currency); err != nil {
			return nil, nil, nil, nil, err
		}
		taxes[settlementID] = append(taxes[settlementID], item)
	}
	if err := taxRows.Err(); err != nil {
		return nil, nil, nil, nil, err
	}
	feeRows, err := s.db.Query(ctx, `SELECT st.id::text,fc.component_code,fc.label,fc.amount,fc.currency
		FROM transaction_fee_components fc JOIN settlements st ON st.id=fc.settlement_id
		WHERE st.payment_id = ANY($1::uuid[]) ORDER BY fc.created_at`, ids)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	defer feeRows.Close()
	for feeRows.Next() {
		var settlementID string
		var item componentChild
		if err := feeRows.Scan(&settlementID, &item.code, &item.label, &item.amount, &item.currency); err != nil {
			return nil, nil, nil, nil, err
		}
		fees[settlementID] = append(fees[settlementID], item)
	}
	if err := feeRows.Err(); err != nil {
		return nil, nil, nil, nil, err
	}
	return settlements, returns, taxes, fees, nil
}

func money(cents int64, currency string) string {
	sign := ""
	if cents < 0 {
		sign = "-"
		cents = -cents
	}
	if currency == "" || currency == "USD" {
		return fmt.Sprintf("%s$%d.%02d", sign, cents/100, cents%100)
	}
	return fmt.Sprintf("%s%d.%02d %s", sign, cents/100, cents%100, currency)
}

func sumSettlements(items []settlementChild) int64 {
	var total int64
	for _, item := range items {
		total += item.amount
	}
	return total
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
