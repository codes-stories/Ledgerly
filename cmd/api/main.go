package main

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/codes-stories/ledgerly/internal/account"
	"github.com/codes-stories/ledgerly/internal/auth"
	beneficiarypkg "github.com/codes-stories/ledgerly/internal/beneficiary"
	cardpkg "github.com/codes-stories/ledgerly/internal/card"
	"github.com/codes-stories/ledgerly/internal/config"
	dbpkg "github.com/codes-stories/ledgerly/internal/database"
	flowpkg "github.com/codes-stories/ledgerly/internal/flow"
	plaidpkg "github.com/codes-stories/ledgerly/internal/integrations/plaid"
	integrationstatus "github.com/codes-stories/ledgerly/internal/integrations/status"
	stripepkg "github.com/codes-stories/ledgerly/internal/integrations/stripe"
	invoicepkg "github.com/codes-stories/ledgerly/internal/invoice"
	authmw "github.com/codes-stories/ledgerly/internal/middleware"
	ops "github.com/codes-stories/ledgerly/internal/operations"
	paymentpkg "github.com/codes-stories/ledgerly/internal/payment"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	cfg, e := config.Load()
	if e != nil {
		log.Fatal(e)
	}
	db, e := dbpkg.NewPool(context.Background(), cfg)
	if e != nil {
		log.Fatal(e)
	}
	defer db.Close()
	tol := ops.Tolerance{Cents: cfg.ReconciliationToleranceCents, Days: cfg.ReconciliationToleranceDays}
	seedReconciliationRun(context.Background(), db, tol)
	r := buildRouter(cfg, db)
	srv := &http.Server{Addr: ":" + cfg.Port, Handler: r, ReadHeaderTimeout: 5 * time.Second}
	errs := make(chan error, 1)
	go func() {
		slog.Info("Ledgerly API listening", "port", cfg.Port, "environment", cfg.AppEnv)
		errs <- srv.ListenAndServe()
	}()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case e := <-errs:
		if e != nil && !errors.Is(e, http.ErrServerClosed) {
			log.Fatal(e)
		}
	case <-ctx.Done():
	}
	shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if e := srv.Shutdown(shut); e != nil {
		slog.Error("HTTP server shutdown failed", "error", e)
	}
}

// buildRouter assembles the full HTTP API so tests can exercise routing and
// permission behavior without starting a server.
func buildRouter(cfg config.Config, db *pgxpool.Pool) http.Handler {
	r := chi.NewRouter()
	r.Use(cors(cfg.WebOrigin))
	r.Use(middleware.RequestID, middleware.RealIP, middleware.Recoverer, middleware.Timeout(15*time.Second), requestLogger)
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200); _, _ = w.Write([]byte("ok")) })
	r.Get("/readyz", func(w http.ResponseWriter, q *http.Request) {
		ctx, cancel := context.WithTimeout(q.Context(), cfg.DBHealthTimeout)
		defer cancel()
		if e := db.Ping(ctx); e != nil {
			http.Error(w, "database unavailable", 503)
			return
		}
		w.WriteHeader(200)
		_, _ = w.Write([]byte("ready"))
	})
	ah := auth.NewHandler(db, cfg.JWTSecret)
	ac := account.New(db)
	ch := cardpkg.NewHandler(db)
	ph := paymentpkg.NewHandler(db, paymentpkg.SimulatedProvider{})
	sh := stripepkg.NewHandler(db, cfg.StripeSecretKey, cfg.StripeWebhookSecret)
	phd := plaidpkg.NewHandler(db, cfg.PlaidClientID, cfg.PlaidSecret, cfg.PlaidEncryptionKey, cfg.PlaidWebhookURL)
	bh := beneficiarypkg.NewHandler(db)
	ih := invoicepkg.NewHandler(db)
	oh := ops.New(db, ops.Tolerance{Cents: cfg.ReconciliationToleranceCents, Days: cfg.ReconciliationToleranceDays})
	fh := flowpkg.NewHandler(db)
	r.Route("/api/v1", func(api chi.Router) {
		api.Route("/auth", ah.Routes)
		api.Route("/webhooks", sh.WebhookRoutes)
		// Invoices are mounted once: chi shares a route tree across groups, so
		// the same pattern cannot be mounted twice. Owners may mutate; the
		// operations role is restricted to GET by invoiceRoleAccess.
		api.Group(func(p chi.Router) {
			p.Use(authmw.Auth(cfg.JWTSecret), invoiceRoleAccess)
			p.Route("/invoices", ih.Routes)
		})
		api.Group(func(p chi.Router) {
			// OPERATIONS is strictly read-only: every non-GET request is
			// rejected with HTTP 403 before any handler runs, including the
			// legacy mutation routes which remain registered for a clear 403
			// rather than a 404.
			p.Use(authmw.Auth(cfg.JWTSecret), authmw.RequireRole("ops"), authmw.ReadOnly())
			p.Route("/ops", func(opsRouter chi.Router) {
				oh.Routes(opsRouter)
				fh.OpsRoutes(opsRouter)
			})
		})
		api.Group(func(p chi.Router) {
			p.Use(authmw.Auth(cfg.JWTSecret), authmw.RequireRole("owner"))
			p.Get("/integrations/status", integrationstatus.Handler(
				cfg.StripeSecretKey, cfg.StripeWebhookSecret,
				cfg.PlaidClientID, cfg.PlaidSecret, cfg.PlaidEncryptionKey,
			))
			p.Route("/accounts", func(accounts chi.Router) {
				ac.Routes(accounts)
				ch.Routes(accounts)
				ph.Routes(accounts)
				bh.Routes(accounts)
				ih.OwnerRoutes(accounts)
				sh.FundingRoutes(accounts)
				phd.Routes(accounts)
				fh.OwnerRoutes(accounts)
			})
		})
	})
	return r
}

// invoiceRoleAccess allows owners to manage invoices while the operations
// role may only read them, on a single shared route tree.
func invoiceRoleAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		owner := authmw.HasRole(r.Context(), "owner")
		ops := authmw.HasRole(r.Context(), "ops")
		if !owner && !ops {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"forbidden"}`))
			return
		}
		if ops && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"operations access is read-only; financial mutations are forbidden"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		next.ServeHTTP(w, r)
		slog.Info("http request", "request_id", middleware.GetReqID(r.Context()), "method", r.Method, "path", r.URL.Path, "duration_ms", time.Since(started).Milliseconds())
	})
}

func cors(allowedOrigin string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin == allowedOrigin || (allowedOrigin == "http://localhost:3000" && origin == "http://127.0.0.1:3000") {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key, Stripe-Signature")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// seedReconciliationRun runs the reconciliation engine once at startup when no
// run exists yet, so operators can inspect results read-only without any
// mutation endpoint. Failures are logged and never fatal: reconciliation is an
// inspection aid, not a startup dependency.
func seedReconciliationRun(ctx context.Context, db *pgxpool.Pool, tol ops.Tolerance) {
	var runs int64
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM reconciliation_runs`).Scan(&runs); err != nil {
		slog.Error("reconciliation startup check failed", "error", err)
		return
	}
	if runs > 0 {
		return
	}
	var uid string
	if err := db.QueryRow(ctx, `SELECT id::text FROM users WHERE role='ops' ORDER BY created_at LIMIT 1`).Scan(&uid); err != nil {
		slog.Warn("reconciliation startup skipped: no ops user", "error", err)
		return
	}
	runID, findings, summary, err := ops.RunReconciliation(ctx, db, uid, tol)
	if err != nil {
		slog.Error("reconciliation startup run failed", "error", err)
		return
	}
	slog.Info("reconciliation startup run completed", "run_id", runID, "findings", findings, "summary", summary)
}
