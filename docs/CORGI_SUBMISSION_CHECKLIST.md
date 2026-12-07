# Corgi submission checklist

Date: 2026-12-06 · Verdict: **READY WITH MINOR LIMITATIONS**

Use this list to reproduce verification before submitting. Nothing below claims live provider behavior; Stripe and Plaid are credential-blocked and documented as such.

## 1. Build and automated checks

- [x] `go build ./...` and `go vet ./...` pass (module `github.com/codes-stories/ledgerly` matches the remote).
- [x] `TEST_DATABASE_URL='postgres://ledgerly:ledgerly_dev_only@localhost:5433/ledgerly?sslmode=disable' go test ./... -count=1` — all packages pass.
- [x] `cd frontend && npm run lint` — 0 errors.
- [x] `cd frontend && npx tsc --noEmit` — clean.
- [x] `cd frontend && npx next build` — all routes build.
- [x] `docker compose build && docker compose up -d` — migrate, api, web, postgres healthy; `/healthz` returns `ok`.
- [x] Migrations apply cleanly, including `000012_reconciliation_classification`.

## 2. Acceptance suite (`cmd/api/acceptance_test.go`, 13/13)

- [x] Receiver ownership on received lists and settlement detail.
- [x] Settlement preview bounds, idempotent create, partial-then-full, concurrent 409/422, remainder return split ($20/$10 of $30).
- [x] Configured tax rule applies through the payment engine.
- [x] Invoice creation with configured two-component tax (10000 + 1800 = 11800), PDF download, ops read-only view, credit note that does not mutate the original.
- [x] Operations mutations rejected with 403 + read-only message (7 routes including reconciliation run/resolve).
- [x] Ops user explorer and shared flow visualizations.
- [x] Authentication required.

## 3. Integration test coverage

- [x] Card scenario: fund 50000 → auth 8000 → settle 6500 (replay-safe) → reverse restores 50000; cancellation idempotent, hold released.
- [x] Payment failure releases the hold with no journal; invalid transitions covered.
- [x] Settlement retained-allocation semantics and relationships covered by acceptance tests.
- [x] Stripe: unique intents, signed success/failure events, duplicate delivery dedup, failed intent leaves journal/balances untouched.
- [x] Plaid: decimal amount precision, stored sync cursor, upsert dedup, no ledger writes.
- [x] Reconciliation: exact match counted as `matched`; `amount_mismatch`, `date_mismatch`, `status_mismatch`, `duplicate_external`, `duplicate_internal`, `missing_external` classified with evidence summaries; `GET /ops/reconciliation/runs` returns the run with summary.

## 4. Live HTTP workflows (compose stack)

- [x] Ops login → `GET /ops/reconciliation/runs` returns persisted runs with summaries.
- [x] `POST /ops/reconciliation/runs` and case resolve → 403 read-only.
- [x] Exact $80/$65/$15: pay 8000 → settle 6500 with blank return → `return_amount_cents=1500` auto-remainder; payment settled 6500 / returned 1500; sender balance 43500; receiver balance 56500.
- [x] Owner and ops flow endpoints return 200 with correct totals (receiver incoming 8000, settled 6500, returned out 1500).
- [x] Route smoke: `/business/received`, `/business/flow`, `/operations/users`, `/login` → 200.

## 5. Documentation

- [x] `README.md` — accurate routes, read-only ops statement, credentials workflow.
- [x] `docs/demo-script.md` — 5-minute demo script.
- [x] `docs/api.md` — includes `GET /ops/reconciliation/runs`; ops listed as GET-only.
- [x] `docs/integrations.md` — reconciliation classification/tolerance/startup-run semantics; credential blockers stated.
- [x] `docs/FINAL_VERIFICATION.md` — results and limitations of this pass.
- [x] `docs/PROJECT_AUDIT.md` — no stale "reconciliation gap" claims.
- [x] `.env.example` — includes `RECONCILIATION_TOLERANCE_CENTS`/`_DAYS`; Stripe/Plaid placeholders empty (accurate).

## 6. Declared limitations (do not overstate)

- [ ] **Stripe live sandbox** — BLOCKED BY CREDENTIALS: no `STRIPE_SECRET_KEY`/`STRIPE_WEBHOOK_SECRET` in `.env`. Code and signed-event tests verified; no live events fabricated.
- [ ] **Plaid live sandbox** — BLOCKED BY CREDENTIALS: no `PLAID_CLIENT_ID`/`PLAID_SECRET`/`PLAID_ENCRYPTION_KEY`. SDK configuration and provider-mock tests verified; no live items fabricated.
- [ ] Card authorization expiration (automatic hold release on expiry) not implemented; cancellation and failure handling are.
- [ ] Ops role is strictly read-only (403 by design); reconciliation runs come from API startup, re-run requires an API restart.
- [ ] Reconciliation findings require imported bank records or duplicate postings; fresh environments show zero findings with a completed run.
- [ ] No browser E2E suite, no CI pipeline, no production/HTTPS deployment target.
- [ ] Card and payout flows are simulators; no real money moves.

## 7. Demo

- [ ] Follow `docs/demo-script.md` end to end (≈5 minutes) before submitting.

## Final verdict

**READY WITH MINOR LIMITATIONS** — all in-repo checks and live workflows pass; the only outstanding items are credential-blocked provider sandboxes and explicitly declared scope limits (card expiry, no CI/E2E, local-only deployment).
