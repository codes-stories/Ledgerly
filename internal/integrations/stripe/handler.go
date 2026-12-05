package stripe

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/your-github-username/ledgerly/internal/middleware"
)

type Handler struct{ service *Service }

func NewHandler(db *pgxpool.Pool, secretKey, webhookSecret string) *Handler {
	return &Handler{service: New(db, secretKey, webhookSecret)}
}

func (h *Handler) FundingRoutes(r chi.Router) {
	r.Post("/{accountID}/funding/stripe/payment-intents", h.createFundingIntent)
}

func (h *Handler) WebhookRoutes(r chi.Router) { r.Post("/stripe", h.webhook) }

func (h *Handler) createFundingIntent(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Amount int64 `json:"amount_cents"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	user, _ := middleware.UserID(r.Context())
	out, err := h.service.CreateFundingIntent(r.Context(), user, chi.URLParam(r, "accountID"), r.Header.Get("Idempotency-Key"), in.Amount)
	switch {
	case errors.Is(err, ErrNotConfigured):
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Stripe sandbox is not configured"})
	case errors.Is(err, ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "account not found"})
	case errors.Is(err, ErrConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case err != nil:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		status := http.StatusCreated
		if out.Duplicate {
			status = http.StatusOK
		}
		writeJSON(w, status, out)
	}
}

func (h *Handler) webhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "webhook payload too large"})
		return
	}
	if err := h.service.ProcessWebhook(r.Context(), body, r.Header.Get("Stripe-Signature")); err != nil {
		if errors.Is(err, ErrSignature) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid webhook signature"})
			return
		}
		if errors.Is(err, ErrNotConfigured) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Stripe webhook is not configured"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "webhook processing failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"received": true})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
