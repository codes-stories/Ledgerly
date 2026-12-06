# Final Verification

Audit date: 2026-12-06

This file is updated as verification runs complete. No provider credentials or live sandbox results are assumed.

## Current status

- Final completion: 80% (see `PROJECT_AUDIT.md` for baseline; current-run additions below).
- Baseline completion: 71% (see `PROJECT_AUDIT.md`).
- Go test/vet, frontend lint/build, Docker build/start, migration verification, card scenario, and API acceptance suite: **passing** (results below).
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
- API-level acceptance suite: 12 subtests in `cmd/api/acceptance_test.go`, all passing.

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
| `cmd/api` acceptance suite (12 subtests: auth, ledger, cards, payments, receiver settlement, returns, tax, explorer, flow, permissions, audit, idempotency) | 12/12 pass |
| `cd frontend && npm run lint` | Pass (0 errors) |
| `cd frontend && npm run build` (Next 16, webpack) | Pass — all routes prerendered/dynamic as expected |
| `docker compose build web && docker compose up -d web` | Pass — image rebuilt, container started |
| Route smoke test (`/business/received`, `/business/flow`, `/operations/users`, `/login`) | All HTTP 200 |
| Favicon asset (`/ledgerly-favicon.png`) | HTTP 200, `image/png`, 218638 bytes |

A test requiring unavailable external credentials must be reported as blocked, not passed (Stripe/Plaid live sandbox: **blocked**, credentials not supplied).

## Remaining limitations

- No browser-level E2E suite; UI verification is lint/build plus route smoke tests.
- No CI pipeline; tests are run locally.
- Stripe/Plaid sandbox end-to-end proof blocked on credentials and webhook config.
- Simulated card and payout flows do not connect to card networks or payment rails.
- Ops mutations are permanently read-only (403); there is no reviewer action path for reconciliation/case resolution over HTTP.
- Production HTTPS/deployment/secrets rotation not provisioned.
