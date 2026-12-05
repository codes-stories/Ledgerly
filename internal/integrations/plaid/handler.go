package plaid

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/your-github-username/ledgerly/internal/middleware"
)

type Handler struct{ service *Service }

func NewHandler(db *pgxpool.Pool, clientID, secret, encryptionKey, webhookURL string) *Handler {
	return &Handler{service: New(db, clientID, secret, encryptionKey, webhookURL)}
}

func (h *Handler) Routes(r chi.Router) {
	r.Post("/{accountID}/plaid/link-token", h.linkToken)
	r.Post("/{accountID}/plaid/exchange", h.exchange)
	r.Get("/{accountID}/plaid/items", h.items)
	r.Post("/{accountID}/plaid/items/{itemID}/sync", h.sync)
	r.Get("/{accountID}/plaid/transactions", h.transactions)
}

func (h *Handler) items(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	items, err := h.service.ListItems(r.Context(), user, chi.URLParam(r, "accountID"))
	if errors.Is(err, ErrNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "account not found"})
		return
	}
	if err != nil {
		write(w, http.StatusInternalServerError, map[string]string{"error": "could not list linked bank accounts"})
		return
	}
	write(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) linkToken(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	token, err := h.service.LinkToken(r.Context(), user, chi.URLParam(r, "accountID"))
	switch {
	case errors.Is(err, ErrNotConfigured):
		write(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrNotFound):
		write(w, http.StatusNotFound, map[string]string{"error": "account not found"})
	case err != nil:
		write(w, http.StatusBadGateway, map[string]string{"error": "could not create Plaid Link token"})
	default:
		write(w, http.StatusOK, map[string]string{"link_token": token})
	}
}

func (h *Handler) exchange(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PublicToken string `json:"public_token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in); err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	user, _ := middleware.UserID(r.Context())
	item, err := h.service.Exchange(r.Context(), user, chi.URLParam(r, "accountID"), in.PublicToken)
	switch {
	case errors.Is(err, ErrNotConfigured):
		write(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrNotFound):
		write(w, http.StatusNotFound, map[string]string{"error": "account not found"})
	case errors.Is(err, ErrConflict):
		write(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case err != nil:
		write(w, http.StatusBadGateway, map[string]string{"error": "could not exchange Plaid public token"})
	default:
		write(w, http.StatusCreated, item)
	}
}

func (h *Handler) sync(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	result, err := h.service.Sync(r.Context(), user, chi.URLParam(r, "accountID"), chi.URLParam(r, "itemID"))
	switch {
	case errors.Is(err, ErrNotConfigured):
		write(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrNotFound):
		write(w, http.StatusNotFound, map[string]string{"error": "Plaid Item not found"})
	case err != nil:
		write(w, http.StatusBadGateway, map[string]string{"error": "Plaid transaction sync failed"})
	default:
		write(w, http.StatusOK, result)
	}
}

func (h *Handler) transactions(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	items, err := h.service.ListExternalTransactions(r.Context(), user, chi.URLParam(r, "accountID"))
	if err != nil {
		write(w, http.StatusInternalServerError, map[string]string{"error": "could not list external transactions"})
		return
	}
	write(w, http.StatusOK, map[string]any{"transactions": items})
}

func write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
