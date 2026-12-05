package auth

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	tokenpkg "github.com/your-github-username/ledgerly/internal/token"
	"golang.org/x/crypto/bcrypt"
)

type Handler struct {
	db     *pgxpool.Pool
	secret string
}

func NewHandler(db *pgxpool.Pool, secret string) *Handler { return &Handler{db: db, secret: secret} }
func (h *Handler) Routes(r chi.Router) {
	r.Post("/register", h.register)
	r.Post("/login", h.login)
	r.Post("/ops-login", h.opsLogin)
}

type registerInput struct {
	Email        string `json:"email"`
	Password     string `json:"password"`
	FullName     string `json:"full_name"`
	BusinessName string `json:"business_name"`
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	var in registerInput
	if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&in); e != nil {
		fail(w, 400, "invalid JSON")
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	in.FullName = strings.TrimSpace(in.FullName)
	in.BusinessName = strings.TrimSpace(in.BusinessName)
	if !strings.Contains(in.Email, "@") || len(in.Password) < 12 || in.FullName == "" || in.BusinessName == "" {
		fail(w, 400, "valid email, full_name, business_name and password of at least 12 characters are required")
		return
	}
	hash, e := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if e != nil {
		fail(w, 500, "password hashing failed")
		return
	}
	tx, e := h.db.Begin(r.Context())
	if e != nil {
		fail(w, 500, "registration unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var uid, bid, aid string
	e = tx.QueryRow(r.Context(), `INSERT INTO users(email,password_hash,full_name) VALUES($1,$2,$3) RETURNING id::text`, in.Email, string(hash), in.FullName).Scan(&uid)
	if e != nil {
		var pgErr *pgconn.PgError
		if errors.As(e, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "users_email_key" {
			fail(w, 409, "email already registered")
		} else {
			fail(w, 500, "could not create user")
		}
		return
	}
	e = tx.QueryRow(r.Context(), `INSERT INTO businesses(legal_name,display_name) VALUES($1,$1) RETURNING id::text`, in.BusinessName).Scan(&bid)
	if e != nil {
		fail(w, 500, "could not create business")
		return
	}
	_, e = tx.Exec(r.Context(), `INSERT INTO business_members(business_id,user_id,role) VALUES($1::uuid,$2::uuid,'owner')`, bid, uid)
	if e != nil {
		fail(w, 500, "could not create membership")
		return
	}
	acctNo := "LDG-" + strings.ToUpper(strings.ReplaceAll(uid, "-", "")[:12])
	e = tx.QueryRow(r.Context(), `INSERT INTO accounts(business_id,account_number) VALUES($1::uuid,$2) RETURNING id::text`, bid, acctNo).Scan(&aid)
	if e != nil {
		fail(w, 500, "could not create account")
		return
	}
	_, e = tx.Exec(r.Context(), `INSERT INTO ledger_accounts(account_id,code,name,account_type,normal_balance) VALUES($1::uuid,$2,$3,'liability','credit')`, aid, "CUST-"+strings.ToUpper(strings.ReplaceAll(aid, "-", "")), in.BusinessName+" customer funds")
	if e != nil {
		fail(w, 500, "could not create ledger account")
		return
	}
	if e = tx.Commit(r.Context()); e != nil {
		fail(w, 500, "could not commit registration")
		return
	}
	h.token(w, uid, "owner", 201)
}

type loginInput struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var in loginInput
	if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&in); e != nil {
		fail(w, 400, "invalid JSON")
		return
	}
	uid, role, ok := h.authenticate(r, in)
	if !ok {
		fail(w, 401, "invalid email or password")
		return
	}
	h.token(w, uid, role, 200)
}

func (h *Handler) opsLogin(w http.ResponseWriter, r *http.Request) {
	var in loginInput
	if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&in); e != nil {
		fail(w, 400, "invalid JSON")
		return
	}
	uid, role, ok := h.authenticate(r, in)
	if !ok || role != "ops" {
		fail(w, 401, "invalid operations credentials")
		return
	}
	h.token(w, uid, role, 200)
}

func (h *Handler) authenticate(r *http.Request, in loginInput) (string, string, bool) {
	var uid, hash, status, role string
	e := h.db.QueryRow(r.Context(), `SELECT id::text,password_hash,status,role FROM users WHERE email=$1`, strings.ToLower(strings.TrimSpace(in.Email))).Scan(&uid, &hash, &status, &role)
	if e != nil || status != "active" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil {
		return "", "", false
	}
	return uid, role, true
}
func (h *Handler) token(w http.ResponseWriter, uid, role string, status int) {
	t, e := tokenpkg.IssueToken(uid, role, h.secret, 12*time.Hour)
	if e != nil {
		fail(w, 500, "token issue failed")
		return
	}
	jsonOut(w, status, map[string]any{"access_token": t, "token_type": "Bearer", "expires_in": 43200, "user_id": uid, "role": role})
}
func jsonOut(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, msg string) {
	jsonOut(w, status, map[string]string{"error": msg})
}
