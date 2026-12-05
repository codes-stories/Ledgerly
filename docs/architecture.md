# Ledgerly architecture (Phase 1)

- Frontend: Next.js + TypeScript (scaffolded separately).
- Backend: Go modular monolith using Chi.
- Database: PostgreSQL 16; source of truth for all financial records.
- Migrations: golang-migrate.
- Money: integer cents, USD for the trial.
- Financial posting: double-entry journal; posted entries are immutable.
- Card authorization/settlement/reversal: internal simulator for the trial.
- External services planned: Stripe sandbox for funding/payment events; Plaid sandbox for external bank transaction records.

## Phase 1 endpoints
- `GET /healthz`: process health.
- `GET /readyz`: database readiness.

## Local startup
See README.md.
