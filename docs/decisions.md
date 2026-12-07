# Decision log

## 2026-12-05 — Phase 1
- Track 3 Neobank selected.
- Go modular monolith; PostgreSQL is source of truth.
- Redis deferred to reduce delivery risk.
- USD integer cents; internal card lifecycle simulator; Stripe sandbox for payment events and Plaid sandbox for external bank records.

## 2026-12-05 — Phase 2
- Registration creates owner, business, membership, USD account and customer liability ledger in one database transaction.
- Demo funding is simulated now and will later be initiated by verified Stripe sandbox events.
- Funding requires an Idempotency-Key and request hash.
- Same key and payload returns original journal; same key with different payload returns HTTP 409.
- Account balance is derived from posted journal entries, not a mutable balance column.
- PostgreSQL validates balanced journal posting and blocks changes to posted journal records.
- Operations role flows are deferred until the owner financial workflow is complete.

## 2026-12-05 — Phase 1 completion pass
- Recreated the missing frontend as a minimal Next.js 15 / React 19 / Tailwind 4 scaffold; the deleted prior scaffold was not restored from Git.
- Moved JWT helpers to `internal/token` to remove the import cycle between auth handlers and middleware.
- Added the required local `JWT_SECRET` to `.env.example` so the documented local configuration can start the API.
- Verified `docker compose up --build -d`, PostgreSQL health, migration completion, API `/healthz` and `/readyz`, and Next.js HTTP 200. The host PostgreSQL port maps to 5433 because port 5432 was already occupied.
- Set the production build command to webpack after Turbopack's worker hit a local process permission error; webpack production build and ESLint both pass.
- Seeded a fictional operations reviewer with a documented demo credential and added role claims to signed JWTs; all account APIs require the owner role.
- Funding idempotency is scoped to both user and account to avoid cross-owner replay reads. Duplicate responses derive amounts from immutable journal entries.

## 2026-12-05 — Phase 3
- Card authorizations are internal simulated events. Active holds live separately from posted ledger transactions.
- Partial settlement releases the entire original hold and posts only the settled amount. Reversal creates a new compensating journal and keeps both original references.
- Card provider event IDs and request hashes are unique and persisted transactionally. Repeated identical events return their original transaction; a reused ID with different content conflicts.

## 2026-12-05 — Phases 4–6
- Outbound payments use a provider interface with an explicitly simulated local implementation. A pending payment reserves funds; completion posts once; return creates a compensating journal.
- Stripe uses official stripe-go v87 PaymentIntents in test mode. Customer balances are credited only after a verified webhook. No secrets or fabricated provider confirmations are checked in.
- Plaid uses official plaid-go v51 Sandbox APIs. Access tokens use AES-GCM encryption at rest. Imported external transactions remain separate from customer ledger postings.

## 2026-12-05 — Phases 7–9
- Operations review is protected by the signed `ops` role and is strictly read-only: all non-GET requests under `/ops/*` return HTTP 403. Reviewers inspect reconciliation findings and audit entries but cannot resolve cases or edit any record; journal history is not editable from the review API.
- Current reconciliation candidate matching uses amount in cents, currency, and transaction date, and is explicitly a human-review aid because imported provider references do not establish an internal transaction identity.
- Owner and ops screens use backend APIs. Authentication tokens are held in browser local storage for this demo; production deployment should move to a secure server-managed session.
