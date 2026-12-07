# 5-minute demo script

Prerequisites: `cp .env.example .env` then `docker compose up --build -d` (PostgreSQL on 5433, API on 8080, dashboard on 3000). No Stripe/Plaid credentials are required for this script; those integrations are documented as credential-blocked in `integrations.md`.

## 0:00–0:30 — Start and health

```sh
docker compose up --build -d
curl -s http://localhost:8080/healthz        # ok
open http://localhost:3000                   # dashboard
```

On first start the API runs one reconciliation run at startup (empty environment → zero findings) so the Operations reconciliation screen has a real completed run to display.

## 0:30–1:30 — Owner register, fund, card scenario

Register an owner on the dashboard (or `POST /api/v1/auth/register`), then fund 50000 cents with an `Idempotency-Key`. Retry the same request → `duplicate: true`; change the amount with the same key → HTTP 409.

Card flow (`POST /accounts/{id}/cards`, then authorize/settle/reverse with provider event IDs):

| Step | Event | Ledger | Holds | Available |
|---|---|---:|---:|---:|
| Fund | — | 50000 | 0 | 50000 |
| Authorize 8000 | `demo-auth-0001` | 50000 | 8000 | 42000 |
| Settle 6500 | `demo-settle-0001` | 43500 | 0 | 43500 |
| Settle 6500 again | same event | 43500 | 0 | 43500 (replay, no second posting) |
| Reverse | `demo-reversal-0001` | 50000 | 0 | 50000 |

## 1:30–3:00 — Payment $80 → settle $65 → return $15

1. Register a second owner (receiver) and fund it 50000.
2. Sender verifies a beneficiary with the receiver's email + account number (`POST /accounts/{id}/beneficiaries/verify`).
3. Preview and confirm a payment of **8000 cents**, then complete it with `POST /accounts/{id}/payments/{pid}/complete` and `{"provider_event_id":"sim-complete-demo-001"}`.
4. Receiver previews a settlement of **6500 cents with the return field blank** — the preview shows `return_amount_cents: 1500` (blank returns the full remainder) — and confirms.
5. Check `GET /accounts/{id}/payments/{pid}/settlement`:

- payment: `settled_cents=6500`, `returned_cents=1500`, `remaining_eligible_cents=0`, status `completed`
- balances: sender **43500** (50000−8000+1500), receiver **56500** (50000+8000−1500)

The settlement allocates funds the receiver already holds; only the compensating return moves money back. Both sides show the settlement and return with journal references.

## 3:00–4:00 — Operations read-only review

Sign in with `ops@ledgerly.test` / `LedgerlyOpsDemo2026!` (or `POST /api/v1/auth/ops-login`):

- Overview, users explorer, payments/transactions detail, flow graphs, external records, audit — all readable.
- Reconciliation screen shows the startup run, its classification breakdown (matched / findings by type) and the findings table. Findings appear when Plaid imports or duplicate postings exist; a fresh environment shows zero findings with a completed run.
- Any mutation attempt returns HTTP 403: `POST /ops/reconciliation/runs`, case resolve, tax-rule writes, settlement actions.

```sh
curl -s -o /dev/null -w '%{http_code}\n' -X POST http://localhost:8080/api/v1/ops/reconciliation/runs \
  -H "Authorization: Bearer $OPS_TOKEN" -H 'Content-Type: application/json' -d '{}'   # 403
```

## 4:00–5:00 — Flow visualization and close

Open owner **Flow** screens (account/payment/transaction) and the matching Operations flow views: nodes and edges show funding → payment → settlement → return with real totals (receiver: incoming 8000, settled 6500, returned out 1500).

Close with the honesty notes: all card/payout rails are simulators; Stripe and Plaid are implemented and test-covered but **blocked on sandbox credentials** for live verification; the operations role is strictly read-only by design.
