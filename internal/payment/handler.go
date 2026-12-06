package payment

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/your-github-username/ledgerly/internal/middleware"
)

type Handler struct{ service *Service }

func NewHandler(db *pgxpool.Pool, provider Provider) *Handler {
	return &Handler{service: New(db, provider)}
}

func (h *Handler) Routes(r chi.Router) {
	r.Get("/{accountID}/payments", h.list)
	r.Get("/{accountID}/payments/received", h.listReceived)
	r.Post("/{accountID}/payments/preview", h.preview)
	r.Post("/{accountID}/payments", h.create)
	r.Get("/{accountID}/payments/{paymentID}", h.get)
	r.Get("/{accountID}/payments/{paymentID}/settlement", h.settlementDetail)
	r.Post("/{accountID}/payments/{paymentID}/settlements/preview", h.previewSettlement)
	r.Post("/{accountID}/payments/{paymentID}/settlements", h.createSettlement)
	r.Post("/{accountID}/payments/confirmations/{confirmationID}/cancel", h.cancelConfirmation)
	r.Post("/{accountID}/payments/{paymentID}/complete", h.complete)
	r.Post("/{accountID}/payments/{paymentID}/fail", h.failPayment)
	r.Post("/{accountID}/payments/{paymentID}/return", h.returnPayment)
}

// listReceived shows completed payments where this account is the receiver.
func (h *Handler) listReceived(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	items, err := h.service.ListReceived(r.Context(), user, chi.URLParam(r, "accountID"))
	switch {
	case errors.Is(err, ErrNotFound):
		write(w, http.StatusNotFound, map[string]string{"error": "account not found"})
	case err != nil:
		write(w, http.StatusInternalServerError, map[string]string{"error": "could not list received payments"})
	default:
		write(w, http.StatusOK, map[string]any{"payments": items})
	}
}

func (h *Handler) settlementDetail(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	detail, err := h.service.GetSettlementDetail(r.Context(), user, chi.URLParam(r, "accountID"), chi.URLParam(r, "paymentID"))
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, pgx.ErrNoRows):
		write(w, http.StatusNotFound, map[string]string{"error": "received payment not found"})
	case errors.Is(err, ErrNotReceiver):
		write(w, http.StatusForbidden, map[string]string{"error": err.Error()})
	case err != nil:
		write(w, http.StatusInternalServerError, map[string]string{"error": "could not load settlement detail"})
	default:
		write(w, http.StatusOK, detail)
	}
}

func (h *Handler) previewSettlement(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SettlementAmount int64  `json:"settlement_amount_cents"`
		ReturnAmount     *int64 `json:"return_amount_cents"`
	}
	if err := decode(w, r, &in); err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	user, _ := middleware.UserID(r.Context())
	preview, err := h.service.PreviewSettlement(r.Context(), user, chi.URLParam(r, "accountID"), chi.URLParam(r, "paymentID"), in.SettlementAmount, in.ReturnAmount)
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, pgx.ErrNoRows):
		write(w, http.StatusNotFound, map[string]string{"error": "received payment not found"})
	case errors.Is(err, ErrNotReceiver):
		write(w, http.StatusForbidden, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrNotEligibleForSettlement):
		write(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrSettlementExceedsEligible):
		write(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	case err != nil:
		write(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		write(w, http.StatusOK, preview)
	}
}

func (h *Handler) createSettlement(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SettlementAmount int64  `json:"settlement_amount_cents"`
		ReturnAmount     *int64 `json:"return_amount_cents"`
	}
	if err := decode(w, r, &in); err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	user, _ := middleware.UserID(r.Context())
	result, err := h.service.CreateSettlement(r.Context(), user, chi.URLParam(r, "accountID"), chi.URLParam(r, "paymentID"), in.SettlementAmount, in.ReturnAmount, r.Header.Get("Idempotency-Key"))
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, pgx.ErrNoRows):
		write(w, http.StatusNotFound, map[string]string{"error": "received payment not found"})
	case errors.Is(err, ErrNotReceiver):
		write(w, http.StatusForbidden, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrNotEligibleForSettlement), errors.Is(err, ErrConflict):
		write(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrSettlementExceedsEligible):
		write(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	case err != nil:
		write(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		status := http.StatusCreated
		if result.Duplicate {
			status = http.StatusOK
		}
		write(w, status, result)
	}
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	items, err := h.service.List(r.Context(), user, chi.URLParam(r, "accountID"))
	if err != nil {
		write(w, http.StatusInternalServerError, map[string]string{"error": "could not list payments"})
		return
	}
	write(w, http.StatusOK, map[string]any{"payments": items})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ConfirmationID string `json:"confirmation_id"`
	}
	if err := decode(w, r, &in); err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	user, _ := middleware.UserID(r.Context())
	out, err := h.service.ConfirmPayment(r.Context(), user, chi.URLParam(r, "accountID"), in.ConfirmationID)
	if errors.Is(err, ErrNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "account not found"})
	} else if errors.Is(err, ErrInsufficient) {
		write(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	} else if errors.Is(err, ErrConflict) {
		write(w, http.StatusConflict, map[string]string{"error": err.Error()})
	} else if errors.Is(err, ErrConfirmationExpired) || errors.Is(err, ErrInvalidState) {
		write(w, http.StatusConflict, map[string]string{"error": err.Error()})
	} else if err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	} else {
		status := http.StatusCreated
		if out.Duplicate {
			status = http.StatusOK
		}
		write(w, status, out)
	}
}

func (h *Handler) preview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		BeneficiaryID    string `json:"beneficiary_id"`
		Amount           int64  `json:"amount_cents"`
		Purpose          string `json:"purpose"`
		InvoiceReference string `json:"invoice_reference"`
	}
	if err := decode(w, r, &in); err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	user, _ := middleware.UserID(r.Context())
	preview, err := h.service.PreviewPayment(r.Context(), user, chi.URLParam(r, "accountID"), in.BeneficiaryID, in.Purpose, in.InvoiceReference, in.Amount)
	switch {
	case errors.Is(err, ErrNotFound):
		write(w, http.StatusNotFound, map[string]string{"error": "account or beneficiary not found"})
	case errors.Is(err, ErrInsufficient):
		write(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrBeneficiaryUnverified):
		write(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	case err != nil:
		write(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		write(w, http.StatusOK, preview)
	}
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	payment, err := h.service.GetOwnedPayment(r.Context(), user, chi.URLParam(r, "accountID"), chi.URLParam(r, "paymentID"), false)
	if errors.Is(err, ErrNotFound) || errors.Is(err, pgx.ErrNoRows) {
		write(w, http.StatusNotFound, map[string]string{"error": "payment not found"})
		return
	}
	if err != nil {
		write(w, http.StatusInternalServerError, map[string]string{"error": "could not load payment"})
		return
	}
	write(w, http.StatusOK, payment)
}

func (h *Handler) cancelConfirmation(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	err := h.service.CancelConfirmation(r.Context(), user, chi.URLParam(r, "accountID"), chi.URLParam(r, "confirmationID"))
	if errors.Is(err, ErrConfirmationExpired) {
		write(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		write(w, http.StatusInternalServerError, map[string]string{"error": "could not cancel payment confirmation"})
		return
	}
	write(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

func (h *Handler) complete(w http.ResponseWriter, r *http.Request) {
	h.change(w, r, "completed")
}

func (h *Handler) returnPayment(w http.ResponseWriter, r *http.Request) {
	h.change(w, r, "returned")
}

func (h *Handler) failPayment(w http.ResponseWriter, r *http.Request) {
	h.change(w, r, "failed")
}

func (h *Handler) change(w http.ResponseWriter, r *http.Request, status string) {
	var in struct {
		ProviderEventID string `json:"provider_event_id"`
	}
	if err := decode(w, r, &in); err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	user, _ := middleware.UserID(r.Context())
	var out Payment
	var err error
	if status == "completed" {
		out, err = h.service.Complete(r.Context(), user, chi.URLParam(r, "accountID"), chi.URLParam(r, "paymentID"), in.ProviderEventID)
	} else if status == "failed" {
		out, err = h.service.Fail(r.Context(), user, chi.URLParam(r, "accountID"), chi.URLParam(r, "paymentID"), in.ProviderEventID)
	} else {
		out, err = h.service.Return(r.Context(), user, chi.URLParam(r, "accountID"), chi.URLParam(r, "paymentID"), in.ProviderEventID)
	}
	switch {
	case errors.Is(err, ErrNotFound):
		write(w, http.StatusNotFound, map[string]string{"error": "payment not found"})
	case errors.Is(err, ErrInvalidState), errors.Is(err, ErrEventConflict):
		write(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case err != nil:
		write(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		responseStatus := http.StatusCreated
		if out.Duplicate {
			responseStatus = http.StatusOK
		}
		write(w, responseStatus, out)
	}
}

func decode(w http.ResponseWriter, r *http.Request, out any) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(out)
}

func write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
