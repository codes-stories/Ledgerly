# Final Verification

Audit date: 2026-12-06

This file is updated as verification runs complete. No provider credentials or live sandbox results are assumed.

## Current status

- Final completion: 88% (see `PROJECT_AUDIT.md` for baseline; current-run additions below).
- Baseline completion: 71% (see `PROJECT_AUDIT.md`).
- Go test/vet, frontend lint/build, Docker build/start, migration verification, card scenario, API acceptance suite, and live HTTP workflow verification: **passing** (results below).
- Stripe: code and signed webhook tests exist; sandbox credentials/delivery evidence not supplied.
- Plaid: code and provider mock/integration tests exist; sandbox credentials not supplied.
- Deployment: local Docker Compose only; no production deployment target/HTTPS configured.

## Current-run deliverables (2026-12-06)

- Receiver-controlled payment settlement with compensating returns (`internal/payment/settlement.go`, migration `000011`): retained-allocation model, preview/create with `Idempotency-Key`, 422 over-settlement, 409 duplicate/conflict, 403 non-receiver, provider `/return` blocked once settlement history exists.
- Strict read-only operations permissions: every mutation under `/ops/*` returns 403 for the ops role (`internal/middleware/auth.go`).
- Operator user financial explorer: search, identity/accounts/transactions detail, lifetime totals (`internal/operations/explorer.go`, `handler.go`).
- Shared read-only financial flow visualizations for owner and ops accounts, payments, transactions, users (`internal/flow/`, frontend `financial-flow.tsx`).
- Owner UI: received payments list/detail with settlement preview/confirm actions, account flow screen, nav and routes.
- Ops UI: mutation buttons removed (settlement review, reconciliation run, case resolve), user explorer/detail, payment/transaction detail views, receiver settlements panel.
- Branding: favicon (`/ledgerly-favicon.png`) and logo (`/ledgerly-logo.png`) wired via Next metadata and `next/image`; Dockerfile runner stage copies `public/` (fixes standalone 404s).
- API-level acceptance suite: 13 subtests in `cmd/api/acceptance_test.go`, all passing.

## Final submission pass (2026-12-06, phases 1-11)

- Repository hygiene: module path `github.com/codes-stories/ledgerly` matches the remote and builds/vet clean; documentation claims corrected where they overstated read-only ops behavior, Plaid decimal conversion, card cancellation, settlement failure handling, or the historical Makefile state.
- Stripe verification (code level): unique PaymentIntent IDs, signed success **and failure** webhook events, duplicate-delivery dedup, failed-intent journal/balance invariance covered in `internal/integrations/stripe/service_integration_test.go`. Live sandbox: **BLOCKED BY CREDENTIALS** (no keys in `.env`); `.env.example` placeholders verified accurate; no secret reaches the frontend.
- Plaid verification (code level): stored sync cursor assertion added; sandbox environment, AES-GCM token storage, upsert dedup and no-ledger-write behavior covered in `internal/integrations/plaid/service_integration_test.go`. Live sandbox: **BLOCKED BY CREDENTIALS**.
- Reconciliation classification upgrade: migration `000012` adds `date_mismatch`/`duplicate_internal` and `reconciliation_runs.summary`; engine extracted to `internal/operations/reconciliation.go` with configurable tolerance (`RECONCILIATION_TOLERANCE_CENTS`/`_DAYS`, default 1/1), evidence summaries for every class, `matched` counts, `GET /ops/reconciliation/runs`, and a startup run when none exists. Ops HTTP remains strictly read-only (403).
- Invoice/tax verification: new acceptance subtest creates an invoice with a configured two-component tax rule (subtotal 10000, tax 1800, total 11800), downloads the PDF, reads it as ops, issues a credit note that does not mutate the original, and lists it.
- Frontend bug fixes: received-list amount column reads `original_received_cents`; settlement rows read `returned_amount_cents`; settlement return placeholder now matches the blank-return-full-remainder semantics; ops transaction detail unwraps `related.payment`; ops payment detail returns expose `journal_transaction_id`.
- Live HTTP verification (compose containers rebuilt): ops login → `GET /ops/reconciliation/runs` with summaries; `POST` run and case resolve → 403 read-only; exact $80/$65/$15 workflow — pay 8000, settle 6500 with blank return (auto remainder 1500), payment `settled_cents=6500`/`returned_cents=1500`, sender balance 43500, receiver balance 56500; owner and ops flow endpoints 200 with correct totals (receiver incoming 8000/settled 6500/returned_out 1500).

## Financial scenario

| Stage | Expected ledger | Expected holds | Expected available | Verified |
|---|---:|---:|---:|---|
| Initial funding | $500.00 | $0.00 | $500.00 | Existing PostgreSQL card integration test asserts this. |
| $80 authorization | $500.00 | $80.00 | $420.00 | Existing PostgreSQL card integration test asserts this. |
| $65 partial settlement | $435.00 | $0.00 | $435.00 | Existing PostgreSQL card integration test asserts this and one settlement debit. |
| $65 reversal | $500.00 | $0.00 | $500.00 | Existing PostgreSQL card integration test asserts compensating journal and restored balance. |

## Test and build results

| Command | Result |
|---|---|
| `go build ./...` | Pass |
| `go vet ./...` | Pass |
| `TEST_DATABASE_URL='postgres://ledgerly:ledgerly_dev_only@localhost:5433/ledgerly?sslmode=disable' go test ./... -count=1` | Pass — all packages `ok` (cmd/api, card, plaid, stripe, ledger, middleware, operations, payment, tax, token) |
| `cmd/api` acceptance suite (13 subtests: auth, ledger, cards, payments, receiver settlement, returns, tax, invoice, explorer, flow, permissions, audit, idempotency) | 13/13 pass |
| `cd frontend && npm run lint` | Pass (0 errors) |
| `cd frontend && npm run build` (Next 16, webpack) | Pass — all routes prerendered/dynamic as expected |
| `docker compose build web && docker compose up -d web` | Pass — image rebuilt, container started |
| Route smoke test (`/business/received`, `/business/flow`, `/operations/users`, `/login`) | All HTTP 200 |
| Favicon asset (`/ledgerly-favicon.png`) | HTTP 200, `image/png`, 218638 bytes |
| Live ops read-only (`POST /ops/reconciliation/runs`, case resolve) | HTTP 403 with read-only message |
| Live $80/$65/$15 settlement workflow | settled 6500, returned 1500, sender 43500, receiver 56500 |
| Live flow endpoints (owner/ops account, payment, transaction) | All HTTP 200 with populated graphs |

A test requiring unavailable external credentials must be reported as blocked, not passed (Stripe/Plaid live sandbox: **blocked**, credentials not supplied).

## Remaining limitations

- No browser-level E2E suite; UI verification is lint/build plus route smoke tests.
- No CI pipeline; tests are run locally.
- Stripe/Plaid sandbox end-to-end proof blocked on credentials and webhook config.
- Simulated card and payout flows do not connect to card networks or payment rails.
- Ops mutations are permanently read-only (403); there is no reviewer action path for reconciliation/case resolution over HTTP. Reconciliation runs are produced by API startup (once, when no run exists) and inspected via `GET /ops/reconciliation/runs`; re-running after new imports requires an API restart.
- Card authorization expiration (automatic hold release on expiry) is not implemented; cancellation and failure handling are.
- Reconciliation findings require imported bank records (Plaid) or duplicate postings; a fresh environment reports zero findings.
- Production HTTPS/deployment/secrets rotation not provisioned.
