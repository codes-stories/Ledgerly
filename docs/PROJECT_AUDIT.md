# Ledgerly Project Audit

Audit date: 2026-12-06  
Scope: repository state at the start of the current audit run (`da377a9` plus local changes), plus the current-run deliverables listed at the end of this document. The pre-existing unstaged `Makefile` deletion is unrelated and excluded.

## Baseline completion

**Initial weighted completion: 71%.** Scores use the requested levels (0/25/50/75/100) and the area weights. “Implemented but unverified” is capped at 75%; placeholders and absent behaviors score lower. Sandbox credentials were not present, so provider end-to-end success is not counted as verified.

| Area | Weight | Baseline score | Weighted contribution | Evidence and assessment |
|---|---:|---:|---:|---|
| Foundation and infrastructure | 8% | 75% | 6.00% | Go/Chi, pgx pool, migrations, Compose and readiness exist (`cmd/api/main.go`, `internal/database/postgres.go`, `migrations/`, `docker-compose.yml`). Structured logging is basic stdlib logging and there are no automated migration/deployment checks. |
| Authentication and authorization | 8% | 75% | 6.00% | bcrypt, signed expiring JWTs, owner/ops middleware and account membership checks exist (`internal/auth/handler.go`, `internal/token/token.go`, `internal/middleware/auth.go`). Demo ops login and isolation tests need stronger HTTP-level verification; browser token storage is localStorage. |
| Accounts and double-entry ledger | 18% | 75% | 13.50% | Integer cents, posting transaction, DB balancing trigger, immutable posted journals, balances, funding idempotency and integration test exist (`internal/ledger/service.go`, `migrations/000002_ledger.up.sql`). Need broader immutability/concurrency/API tests and consistent auditing for financial operations. |
| Card lifecycle | 12% | 75% | 9.00% | Authorization, holds, partial settlement, reversal, event deduplication and the $500/$80/$65 scenario are implemented and covered in `internal/card/service_integration_test.go`. Authorization cancellation/expiration is absent; duplicate concurrency and conflicting-event tests are incomplete. |
| Outbound payments | 10% | 75% | 7.50% | Pending reserve, completion, return compensation, idempotency, insufficient-funds checks and PostgreSQL lifecycle tests exist (`internal/payment/service.go`, `internal/payment/service_integration_test.go`). Failed state/event, provider failure recovery, return concurrency and broader event-conflict tests are absent. Provider is explicitly simulated. |
| Stripe integration | 10% | 75% | 7.50% | Official stripe-go PaymentIntent client, signature verification, durable event deduplication and mock-signed webhook integration test exist (`internal/integrations/stripe/`). Test credentials/webhook delivery were not supplied; live sandbox verification remains outstanding. |
| Plaid integration | 10% | 75% | 7.50% | SDK-backed Link/exchange, encrypted access tokens, cursor sync/upsert and import tests exist (`internal/integrations/plaid/`). No credentials were supplied. Amount conversion currently accepts a float-based SDK amount and needs a precision-safe review; live sandbox not verified. |
| Operations and reconciliation | 12% | 50% | 6.00% | Reviewer APIs, cases, notes and audit records exist (`internal/operations/handler.go`). Reconciliation currently uses exact cents/date and has incomplete duplicate/status/tolerance behavior; tests are absent and case details are shallow. |
| Owner and operations frontend | 7% | 75% | 5.25% | Separate route-based screens use backend APIs (`frontend/src/app/owner-pages.tsx`, `operations-pages.tsx`, `integrations-panel.tsx`). Build/lint passed previously; browser-level role/navigation/error-state tests are absent. |
| Testing, documentation, deployment | 5% | 50% | 2.50% | README and operational docs, Go integration tests, frontend checks and Docker build exist. No complete CI/e2e suite; production deployment/HTTPS is not configured; real sandbox evidence is unavailable. |
| **Total** | **100%** |  | **71.00%** | Weighted sum. |

## Implemented

- Go modular monolith with Chi, pgx/PostgreSQL, role-aware JWT authentication, owner/business ownership checks, registration and operations demo login.
- USD integer-cent double-entry postings, database balance enforcement, immutable posted journal rows, derived ledger/hold/available balances, funding idempotency.
- Internal simulated card authorization, hold, partial settlement and compensating reversal. The required balance sequence is covered by a PostgreSQL integration test.
- Simulated outbound payment reservation, completion, return compensation and idempotency.
- Stripe test-mode PaymentIntent and verified webhook implementation; signed test webhook coverage.
- Plaid Sandbox Link/exchange, encrypted token storage, transaction cursor synchronization and external transaction persistence.
- Reviewer views/APIs, reconciliation findings, case resolution notes, and audit listing.
- Owner and reviewer frontends with separate pages, transaction/payment flows, statements, sandbox setup screens and ops workflows.

## Partial, missing, broken, or unverified

- **Missing lifecycle states:** card authorization cancellation/expiry and outbound payment failure are not represented in database state constraints or service APIs.
- **Reconciliation gap:** no documented tolerance matching; duplicate-internal detection is incomplete; matching primarily compares exact cents and calendar date. Existing reconciliation has no dedicated integration tests.
- **Precision risk:** Plaid SDK values are converted from a `float64`; review and replace calculations with decimal-safe conversion at the boundary.
- **Credential blockers:** no Stripe/Plaid sandbox credentials or provider-run evidence. The implementation must be documented as credential-dependent, not proven end-to-end.
- **Audit coverage:** case/run operations are audited, but audit coverage for other sensitive business/financial actions should be confirmed and extended where absent.
- **Verification gaps:** no browser E2E/API test suite, no concurrency suite for all card/payment event transitions, and no CI pipeline.
- **Deployment:** local Docker Compose is the supported environment; production HTTPS/deployment/secrets rotation are not provisioned.

## Critical risks and blockers

1. Reconciliation conclusions must not be treated as automatic ledger corrections; reviewer resolution is recorded, but matching logic needs stronger tests and careful duplicate handling.
2. Stripe and Plaid live sandbox proof is blocked until the operator supplies test credentials and configures webhooks.
3. Simulated card and payout flows do not connect to card networks or payment rails.
4. The local pre-existing `Makefile` deletion is outside this audit and must not be accidentally committed.

## Baseline test evidence

At audit start, the repository contained PostgreSQL integration tests for ledger funding, card lifecycle, outbound payments, Stripe webhook processing, and Plaid sync, plus unit tests for token/middleware/provider behavior. Prior work recorded Go tests/vet and frontend lint/build as passing. This audit run will rerun checks and update `docs/FINAL_VERIFICATION.md` with actual results; no live Stripe/Plaid evidence is claimed.

## Current-run additions (2026-12-06)

Delivered on top of the baseline above; detailed verification results are in `FINAL_VERIFICATION.md`:

- **Receiver-controlled settlement** (`internal/payment/settlement.go`, migration `000011_receiver_settlement`): retained-allocation model — receivers allocate funds already held; unsettled remainders return to senders via compensating journals. Preview/create endpoints with `Idempotency-Key`, request-hash conflict detection (409), over-settlement rejection (422), non-receiver access rejection (403), DB constraint `settled + returned <= amount`, provider `/return` blocked once settlement history exists. Tax/fee only via `taxpkg.Calculate` with explicit zero-reason when no rule matches.
- **Strict read-only operations**: all `POST`/`PUT`/`PATCH`/`DELETE` under `/ops/*` return 403 for the ops role (settlement review actions, reconciliation run, case resolve, tax-rule writes removed from HTTP reach). Ops UI mutation buttons stripped accordingly.
- **User financial explorer** (`internal/operations/explorer.go`): user search (empty query returns all users), user detail with identity/businesses/lifetime totals, accounts, unified transaction history, payment and transaction detail with settlements/returns/relationships; account numbers masked.
- **Financial flow visualizations** (`internal/flow/` + `frontend/src/app/financial-flow.tsx`): shared read-only flow graphs (nodes, edges, totals) for owner accounts/payments/transactions and ops users/payments/transactions; owner Transaction/Payment details embed flow sections; owner Flow screen and ops user detail use them.
- **Owner settlement UI**: Received payments list/detail with settlement breakdown, preview→confirm modal (`Idempotency-Key: settle-<uuid>`), settlements/returns tables.
- **Branding**: `frontend/public/ledgerly-favicon.png` (512×512) served via Next `metadata.icons`; `frontend/public/ledgerly-logo.png` (1499×428) via `next/image` in topbar and auth header; Dockerfile runner stage copies `public/` (standalone output does not include it).
- **Acceptance suite**: `cmd/api/acceptance_test.go` — 12 API-level subtests covering auth/permissions, ledger funding, card lifecycle, outbound payments, receiver settlement, compensating returns, tax application, explorer, flow graphs, ops read-only 403s, audit logging and idempotency. All passing against a live PostgreSQL test schema.
- **Route convention**: explicit `page.tsx` files for all new screens (`business/received`, `business/received/[id]`, `business/flow`, `operations/users`, `operations/users/[id]`) re-exporting the single-shell `app/page.tsx`.
