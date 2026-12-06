package invoice

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/your-github-username/ledgerly/internal/middleware"
)

type Handler struct{ service *Service }

func NewHandler(db *pgxpool.Pool) *Handler { return &Handler{service: New(db)} }

func (h *Handler) OwnerRoutes(r chi.Router) {
	r.Get("/{accountID}/invoices", h.list)
	r.Post("/{accountID}/invoices", h.create)
}

func (h *Handler) Routes(r chi.Router) {
	r.Get("/{invoiceID}", h.get)
	r.Get("/{invoiceID}/download", h.download)
	r.Post("/{invoiceID}/credit-notes", h.adjustment("credit_note"))
	r.Post("/{invoiceID}/debit-notes", h.adjustment("debit_note"))
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	items, err := h.service.List(r.Context(), user, chi.URLParam(r, "accountID"))
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "could not list invoices"})
		return
	}
	writeJSON(w, 200, map[string]any{"invoices": items})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in CreateInput
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768)).Decode(&in) != nil {
		writeJSON(w, 400, map[string]string{"error": "invalid JSON"})
		return
	}
	user, _ := middleware.UserID(r.Context())
	item, err := h.service.Create(r.Context(), user, chi.URLParam(r, "accountID"), in)
	if err != nil {
		writeJSON(w, 422, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 201, item)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	operations := middleware.HasRole(r.Context(), "ops")
	item, _, err := h.service.Get(r.Context(), user, chi.URLParam(r, "invoiceID"), operations)
	if err != nil {
		status := 500
		if err.Error() == "invoice not found" {
			status = 404
		}
		writeJSON(w, status, map[string]string{"error": "could not load invoice"})
		return
	}
	writeJSON(w, 200, item)
}

func (h *Handler) download(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	operations := middleware.HasRole(r.Context(), "ops")
	item, pdf, err := h.service.Get(r.Context(), user, chi.URLParam(r, "invoiceID"), operations)
	if err != nil {
		status := 500
		if err.Error() == "invoice not found" {
			status = 404
		}
		writeJSON(w, status, map[string]string{"error": "could not download invoice"})
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s.pdf\"", item.Number))
	w.Header().Set("Content-Length", fmt.Sprint(len(pdf)))
	w.WriteHeader(200)
	_, _ = w.Write(pdf)
}

func (h *Handler) adjustment(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Amount int64  `json:"amount_cents"`
			Reason string `json:"reason"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in) != nil || in.Amount <= 0 || len(in.Reason) < 3 || len(in.Reason) > 1000 {
			writeJSON(w, 400, map[string]string{"error": "valid amount and reason are required"})
			return
		}
		user, _ := middleware.UserID(r.Context())
		id, err := h.service.CreateAdjustment(r.Context(), user, chi.URLParam(r, "invoiceID"), kind, in.Amount, in.Reason, middleware.HasRole(r.Context(), "ops"))
		if err != nil {
			status := 422
			if errors.Is(err, errNotAuthorized) {
				status = 404
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]string{"id": id, "type": kind, "status": "issued", "note": "Adjustment documents do not mutate the original invoice."})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
