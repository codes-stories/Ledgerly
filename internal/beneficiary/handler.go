package beneficiary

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
	r.Post("/{accountID}/beneficiaries/verify", h.verify)
	r.Get("/{accountID}/beneficiaries/{beneficiaryID}", h.get)
}

func (h *Handler) verify(w http.ResponseWriter, r *http.Request) {
	var input VerifyInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	userID, _ := middleware.UserID(r.Context())
	beneficiary, err := h.service.Verify(r.Context(), userID, chi.URLParam(r, "accountID"), input)
	switch {
	case errors.Is(err, ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "account not found"})
	case err != nil:
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusOK, beneficiary)
	}
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	userID, _ := middleware.UserID(r.Context())
	beneficiary, err := h.service.Get(r.Context(), userID, chi.URLParam(r, "accountID"), chi.URLParam(r, "beneficiaryID"))
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "beneficiary not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load beneficiary"})
		return
	}
	writeJSON(w, http.StatusOK, beneficiary)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
