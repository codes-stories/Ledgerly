package flow

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/your-github-username/ledgerly/internal/middleware"
)

// Handler exposes read-only financial flow endpoints for business owners and
// operations. No endpoint in this package can mutate financial state.
type Handler struct {
	service *Service
	db      *pgxpool.Pool
}

func NewHandler(db *pgxpool.Pool) *Handler {
	return &Handler{service: New(db), db: db}
}

// OwnerRoutes are mounted under /api/v1/accounts for the owner role. Each
// handler verifies the account (or its transactions) belongs to the caller.
func (h *Handler) OwnerRoutes(r chi.Router) {
	r.Get("/{accountID}/financial-flow", h.ownerAccountFlow)
	r.Get("/{accountID}/payments/{paymentID}/flow", h.ownerPaymentFlow)
	r.Get("/{accountID}/transactions/{transactionID}/flow", h.ownerTransactionFlow)
}

// OpsRoutes are mounted under /api/v1/ops behind the read-only operations
// middleware; operators may inspect any user's flow but never mutate it.
func (h *Handler) OpsRoutes(r chi.Router) {
	r.Get("/users/{userID}/financial-flow", h.opsUserFlow)
	r.Get("/payments/{paymentID}/flow", h.opsPaymentFlow)
	r.Get("/transactions/{transactionID}/flow", h.opsTransactionFlow)
}

func (h *Handler) ownerAccountFlow(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	accountID := chi.URLParam(r, "accountID")
	owned, err := h.ownsAccount(r.Context(), user, accountID)
	if err != nil {
		fail(w)
		return
	}
	if !owned {
		write(w, http.StatusNotFound, map[string]string{"error": "account not found"})
		return
	}
	graph, err := h.service.AccountGraph(r.Context(), accountID)
	if errors.Is(err, ErrNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "account not found"})
		return
	}
	if err != nil {
		fail(w)
		return
	}
	write(w, http.StatusOK, graph)
}

func (h *Handler) ownerPaymentFlow(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	accountID, paymentID := chi.URLParam(r, "accountID"), chi.URLParam(r, "paymentID")
	owned, err := h.ownsAccount(r.Context(), user, accountID)
	if err != nil {
		fail(w)
		return
	}
	if !owned {
		write(w, http.StatusNotFound, map[string]string{"error": "account not found"})
		return
	}
	var party bool
	if err := h.db.QueryRow(r.Context(), `SELECT (p.account_id=$1::uuid OR p.receiver_account_id=$1::uuid) FROM payments p WHERE p.id=$2::uuid`,
		accountID, paymentID).Scan(&party); errors.Is(err, pgx.ErrNoRows) {
		write(w, http.StatusNotFound, map[string]string{"error": "payment not found"})
		return
	} else if err != nil {
		fail(w)
		return
	}
	if !party {
		write(w, http.StatusNotFound, map[string]string{"error": "payment not found"})
		return
	}
	graph, err := h.service.PaymentGraph(r.Context(), paymentID)
	if errors.Is(err, ErrNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "payment not found"})
		return
	}
	if err != nil {
		fail(w)
		return
	}
	write(w, http.StatusOK, graph)
}

func (h *Handler) ownerTransactionFlow(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	accountID, journalID := chi.URLParam(r, "accountID"), chi.URLParam(r, "transactionID")
	owned, err := h.ownsAccount(r.Context(), user, accountID)
	if err != nil {
		fail(w)
		return
	}
	if !owned {
		write(w, http.StatusNotFound, map[string]string{"error": "transaction not found"})
		return
	}
	var touches bool
	if err := h.db.QueryRow(r.Context(), `SELECT EXISTS(
		SELECT 1 FROM journal_entries je JOIN ledger_accounts la ON la.id=je.ledger_account_id
		WHERE je.journal_transaction_id=$1::uuid AND la.account_id=$2::uuid)`, journalID, accountID).Scan(&touches); err != nil {
		fail(w)
		return
	}
	if !touches {
		write(w, http.StatusNotFound, map[string]string{"error": "transaction not found"})
		return
	}
	graph, err := h.service.TransactionGraph(r.Context(), journalID)
	if errors.Is(err, ErrNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "transaction not found"})
		return
	}
	if err != nil {
		fail(w)
		return
	}
	write(w, http.StatusOK, graph)
}

func (h *Handler) opsUserFlow(w http.ResponseWriter, r *http.Request) {
	graph, err := h.service.UserGraph(r.Context(), chi.URLParam(r, "userID"))
	if errors.Is(err, ErrNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	if err != nil {
		fail(w)
		return
	}
	write(w, http.StatusOK, graph)
}

func (h *Handler) opsPaymentFlow(w http.ResponseWriter, r *http.Request) {
	graph, err := h.service.PaymentGraph(r.Context(), chi.URLParam(r, "paymentID"))
	if errors.Is(err, ErrNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "payment not found"})
		return
	}
	if err != nil {
		fail(w)
		return
	}
	write(w, http.StatusOK, graph)
}

func (h *Handler) opsTransactionFlow(w http.ResponseWriter, r *http.Request) {
	graph, err := h.service.TransactionGraph(r.Context(), chi.URLParam(r, "transactionID"))
	if errors.Is(err, ErrNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "transaction not found"})
		return
	}
	if err != nil {
		fail(w)
		return
	}
	write(w, http.StatusOK, graph)
}

func (h *Handler) ownsAccount(ctx context.Context, user, account string) (bool, error) {
	var owned bool
	err := h.db.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM accounts a JOIN business_members bm ON bm.business_id=a.business_id
		WHERE a.id=$1::uuid AND bm.user_id=$2::uuid AND bm.role='owner')`, account, user).Scan(&owned)
	return owned, err
}

func fail(w http.ResponseWriter) {
	write(w, http.StatusInternalServerError, map[string]string{"error": "financial flow request failed"})
}

func write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
