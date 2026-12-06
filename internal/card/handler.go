package card

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/your-github-username/ledgerly/internal/middleware"
)

type Handler struct{ service *Service }

func NewHandler(db *pgxpool.Pool) *Handler { return &Handler{service: New(db)} }

func (h *Handler) Routes(r chi.Router) {
	r.Route("/{accountID}/cards", func(cards chi.Router) {
		cards.Get("/", h.listCards)
		cards.Post("/", h.createCard)
		cards.Post("/{cardID}/freeze", h.freezeCard)
		cards.Post("/{cardID}/unfreeze", h.unfreezeCard)
		cards.Post("/{cardID}/authorize", h.authorize)
	})
	r.Get("/{accountID}/card-transactions", h.listTransactions)
	r.Post("/{accountID}/card-transactions/{transactionID}/settle", h.settle)
	r.Post("/{accountID}/card-transactions/{transactionID}/reverse", h.reverse)
	r.Post("/{accountID}/card-transactions/{transactionID}/cancel", h.cancel)
}

func (h *Handler) freezeCard(w http.ResponseWriter, r *http.Request) { h.setCardStatus(w, r, "frozen") }
func (h *Handler) unfreezeCard(w http.ResponseWriter, r *http.Request) {
	h.setCardStatus(w, r, "active")
}
func (h *Handler) setCardStatus(w http.ResponseWriter, r *http.Request, status string) {
	user, _ := middleware.UserID(r.Context())
	card, err := h.service.SetCardStatus(r.Context(), user, chi.URLParam(r, "accountID"), chi.URLParam(r, "cardID"), status)
	if errors.Is(err, ErrNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "card not found"})
		return
	}
	if err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	write(w, http.StatusOK, card)
}

func (h *Handler) createCard(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	card, err := h.service.CreateCard(r.Context(), user, chi.URLParam(r, "accountID"))
	if errors.Is(err, ErrNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "account not found"})
	} else if err != nil {
		write(w, http.StatusInternalServerError, map[string]string{"error": "could not create card"})
	} else {
		write(w, http.StatusCreated, card)
	}
}

func (h *Handler) listCards(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	cards, err := h.service.ListCards(r.Context(), user, chi.URLParam(r, "accountID"))
	if err != nil {
		write(w, http.StatusInternalServerError, map[string]string{"error": "could not list cards"})
		return
	}
	write(w, http.StatusOK, map[string]any{"cards": cards})
}

func (h *Handler) authorize(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProviderEventID string `json:"provider_event_id"`
		Merchant        string `json:"merchant"`
		Amount          int64  `json:"amount_cents"`
	}
	if err := decode(w, r, &in); err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	user, _ := middleware.UserID(r.Context())
	out, err := h.service.Authorize(r.Context(), user, chi.URLParam(r, "accountID"), chi.URLParam(r, "cardID"), in.ProviderEventID, in.Merchant, in.Amount)
	h.respond(w, out, err, http.StatusCreated)
}

func (h *Handler) settle(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProviderEventID string `json:"provider_event_id"`
		Amount          int64  `json:"amount_cents"`
	}
	if err := decode(w, r, &in); err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	user, _ := middleware.UserID(r.Context())
	out, err := h.service.Settle(r.Context(), user, chi.URLParam(r, "accountID"), chi.URLParam(r, "transactionID"), in.ProviderEventID, in.Amount)
	h.respond(w, out, err, http.StatusCreated)
}

func (h *Handler) reverse(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProviderEventID string `json:"provider_event_id"`
	}
	if err := decode(w, r, &in); err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	user, _ := middleware.UserID(r.Context())
	out, err := h.service.Reverse(r.Context(), user, chi.URLParam(r, "accountID"), chi.URLParam(r, "transactionID"), in.ProviderEventID)
	h.respond(w, out, err, http.StatusCreated)
}

func (h *Handler) cancel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProviderEventID string `json:"provider_event_id"`
	}
	if err := decode(w, r, &in); err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	user, _ := middleware.UserID(r.Context())
	out, err := h.service.Cancel(r.Context(), user, chi.URLParam(r, "accountID"), chi.URLParam(r, "transactionID"), in.ProviderEventID)
	h.respond(w, out, err, http.StatusOK)
}

func (h *Handler) listTransactions(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserID(r.Context())
	items, err := h.service.ListTransactions(r.Context(), user, chi.URLParam(r, "accountID"))
	if err != nil {
		write(w, http.StatusInternalServerError, map[string]string{"error": "could not list card transactions"})
		return
	}
	write(w, http.StatusOK, map[string]any{"card_transactions": items})
}

func (h *Handler) respond(w http.ResponseWriter, out CardTransaction, err error, success int) {
	switch {
	case errors.Is(err, ErrNotFound):
		write(w, http.StatusNotFound, map[string]string{"error": "account or card transaction not found"})
	case errors.Is(err, ErrEventConflict), errors.Is(err, ErrInvalidState):
		write(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrInsufficient):
		write(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	case err != nil:
		write(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		status := success
		if out.Duplicate {
			status = http.StatusOK
		}
		write(w, status, out)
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
