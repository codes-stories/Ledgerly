# Ledgerly architecture

Ledgerly is a modular monolith. The Go API serves owner, operations, payment, card, webhook, and integration routes. PostgreSQL 16 is the source of truth; Redis and distributed messaging are not required for the current workflows.

## Backend modules

- `auth` registers businesses and authenticates owners/reviewers; bcrypt hashes passwords and signed JWTs carry the role.
- `ledger` posts balanced immutable journal entries atomically and derives balances from entries.
- `card` stores internal simulator events and pending holds; `payment` reserves funds and posts completion/return entries once.
- `integrations/stripe` creates Stripe test PaymentIntents and accepts verified webhook events.
- `integrations/plaid` creates Sandbox Link tokens, exchanges access tokens, and syncs external records separately from internal ledger history.
- `operations` provides ops-role cross-business review, reconciliation cases, note-based resolutions, and audit entries.

HTTP handlers validate and format requests; service code owns lifecycle rules and transactions; PostgreSQL constraints protect balanced postings, uniqueness, and ownership relationships. The API uses a pgx pool, request IDs, recovery, bounded request timeouts, readiness checks, and origin-restricted CORS.

## Financial data flow

Each customer USD account has a liability ledger account. Funding debits platform cash and credits that liability; spending debits the liability and credits platform cash. Holds remain outside the journal until capture. A return or reversal adds a new compensating journal. Posted journal records cannot be rewritten.

Stripe webhook events are signature checked before processing and uniquely persisted by provider/event ID. Plaid external transactions are imported for review and never post to customer balances. Reconciliation uses cents, currency, date, and status to create review cases; the heuristic cannot prove provider identity and does not mutate the ledger.

## Frontend and local runtime

Next.js App Router provides owner and operations screens. The browser calls the Go API with a bearer JWT. The development API permits the configured `WEB_ORIGIN` (default `http://localhost:3000`). In production, serve both apps over HTTPS and replace browser-local token storage with server-managed secure sessions.

Docker Compose runs PostgreSQL, migrations, the API, and the standalone Next.js frontend. For frontend development, run `cd frontend && npm run dev` separately.
