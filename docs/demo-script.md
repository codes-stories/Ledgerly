# Local demo script

## Start services

```sh
cp .env.example .env
docker compose up --build
```

PostgreSQL is exposed on host port 5433; API listens on 8080.

## Operations login

Use `ops@ledgerly.test` / `LedgerlyOpsDemo2026!` in the operations sign-in screen or with `POST /api/v1/auth/ops-login`. Review cross-business balances, transactions, cards, payments, webhook events, external transactions, and audit entries. Run a reconciliation, open its cases, and resolve one with a note; inspect the audit log afterward.

## Owner funding

Register a fictional owner with `POST /api/v1/auth/register`, copy `access_token`, list `/api/v1/accounts`, then post `{"amount_cents":50000}` to `/api/v1/accounts/{id}/fund` with `Idempotency-Key: demo-fund-0001`.

Check `/api/v1/accounts/{id}/balance`: ledger 50000, holds 0, available 50000. Retry the exact request and observe `duplicate: true`; change the amount with the same key and observe HTTP 409.

## Card partial settlement

Create a card with `POST /api/v1/accounts/{id}/cards`. Authorize 8000 cents with event ID `demo-auth-0001`; balance remains 50000, holds become 8000, available becomes 42000. Settle 6500 cents with event ID `demo-settle-0001`; ledger and available become 43500 and holds become zero. Repeat the same settlement event; it returns the original event and does not post again. Reverse with event ID `demo-reversal-0001`; ledger and available return to 50000.

All activity above is simulated. No real funds move.

## Dashboards and Plaid

Start the frontend with `cd frontend && npm run dev`, then sign in as an owner to see API-derived balances, posted activity, card holds, and payment status. Create a demo card and use the API event simulator for authorization, settlement, and reversal.

When Plaid Sandbox credentials are configured, connect using the Link token and public-token exchange endpoints, then call the item transaction sync endpoint. Imported rows appear in the operations External records tab and are not internal ledger entries. Without credentials, the provider-backed integration tests exercise pagination/upsert behavior with a fake provider and do not claim live sandbox verification.
