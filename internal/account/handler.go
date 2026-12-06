package account

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/your-github-username/ledgerly/internal/ledger"
	"github.com/your-github-username/ledgerly/internal/middleware"
)

type Handler struct{ s *ledger.Service }

func New(db *pgxpool.Pool) *Handler { return &Handler{s: ledger.New(db)} }
func (h *Handler) Routes(r chi.Router) {
	r.Get("/", h.list)
	r.Get("/{accountID}/balance", h.balance)
	r.Get("/{accountID}/transactions", h.transactions)
	r.Get("/{accountID}/transactions/{transactionID}", h.transaction)
	r.Post("/{accountID}/fund", h.fund)
}
func (h *Handler) transactions(w http.ResponseWriter, r *http.Request) {
	uid, _ := middleware.UserID(r.Context())
	aid := chi.URLParam(r, "accountID")
	if _, e := h.s.Balance(r.Context(), uid, aid); errors.Is(e, ledger.ErrAccountNotFound) {
		write(w, 404, map[string]string{"error": "account not found"})
		return
	} else if e != nil {
		write(w, 500, map[string]string{"error": "could not read transactions"})
		return
	}
	t, e := h.s.Transactions(r.Context(), uid, aid)
	if e != nil {
		write(w, 500, map[string]string{"error": "could not read transactions"})
		return
	}
	write(w, 200, map[string]any{"transactions": t})
}
func (h *Handler) transaction(w http.ResponseWriter, r *http.Request) {
	uid, _ := middleware.UserID(r.Context())
	item, err := h.s.Transaction(r.Context(), uid, chi.URLParam(r, "accountID"), chi.URLParam(r, "transactionID"))
	if errors.Is(err, ledger.ErrAccountNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "transaction not found"})
		return
	}
	if err != nil {
		write(w, http.StatusInternalServerError, map[string]string{"error": "could not read transaction"})
		return
	}
	write(w, http.StatusOK, item)
}
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	uid, _ := middleware.UserID(r.Context())
	a, e := h.s.List(r.Context(), uid)
	if e != nil {
		write(w, 500, map[string]string{"error": "could not list accounts"})
		return
	}
	write(w, 200, map[string]any{"accounts": a})
}
func (h *Handler) balance(w http.ResponseWriter, r *http.Request) {
	uid, _ := middleware.UserID(r.Context())
	b, e := h.s.Balance(r.Context(), uid, chi.URLParam(r, "accountID"))
	if errors.Is(e, ledger.ErrAccountNotFound) {
		write(w, 404, map[string]string{"error": "account not found"})
		return
	}
	if e != nil {
		write(w, 500, map[string]string{"error": "could not read balance"})
		return
	}
	write(w, 200, b)
}
func (h *Handler) fund(w http.ResponseWriter, r *http.Request) {
	uid, _ := middleware.UserID(r.Context())
	var in struct {
		Amount int64 `json:"amount_cents"`
	}
	if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); e != nil {
		write(w, 400, map[string]string{"error": "invalid JSON"})
		return
	}
	out, e := h.s.Fund(r.Context(), uid, chi.URLParam(r, "accountID"), r.Header.Get("Idempotency-Key"), in.Amount)
	if errors.Is(e, ledger.ErrAccountNotFound) {
		write(w, 404, map[string]string{"error": "account not found"})
		return
	}
	if errors.Is(e, ledger.ErrIdempotencyConflict) {
		write(w, 409, map[string]string{"error": "idempotency key reused with a different request"})
		return
	}
	if e != nil {
		write(w, 400, map[string]string{"error": e.Error()})
		return
	}
	status := 201
	if out.Duplicate {
		status = 200
	}
	write(w, status, out)
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
