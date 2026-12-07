# Ledgerly — Financial operations platform

Ledgerly is a simulated, ledger-driven business finance platform. It uses fictional data, USD integer cents, and sandbox integrations; it is not a bank and does not connect real financial accounts.

## Current implementation status

- Phases 1–7: Go/Chi API, PostgreSQL 16, immutable double-entry ledger, account ownership, card/payment lifecycles, Stripe test-mode funding, Plaid Sandbox import, and operations reconciliation/case audit workflows.
- Card authorizations can be cancelled before settlement, releasing holds without a journal. Concurrent duplicate settlement requests post one debit only.
- Simulated outbound payments support pending, completed, failed, and returned states. Failure releases the reservation; returns post an auditable compensating journal.
- Owner UI: responsive API-backed dashboard, activity details, CSV statement, card lifecycle controls, payment tracking, Stripe Elements funding flow, and Plaid Link/import activity.
- Operations UI: separate role-gated workspace with account and business views, searchable/paginated records, read-only reconciliation findings, webhook/external activity, and audit review. The operations role is strictly read-only — every mutation returns HTTP 403.
- Backend login and role enforcement are server-side. Owner account APIs verify business membership; operations APIs require the `ops` role.
- Sandbox credentials and provider event verification remain operator setup work. See [roadmap](docs/roadmap.md) and [integration setup](docs/integrations.md).

## Start

```bash
cp .env.example .env
docker compose up --build
```

## Register a fictional business owner

```bash
curl -X POST http://localhost:8080/api/v1/auth/register \
 -H 'Content-Type: application/json' \
 -d '{"email":"owner@example.test","password":"LedgerlyDemoPassword123!","full_name":"Alex Morgan","business_name":"Northstar Studio LLC"}'
```

Copy the returned `access_token`.

## Operations demo login

```bash
curl -X POST http://localhost:8080/api/v1/auth/ops-login \
 -H 'Content-Type: application/json' \
 -d '{"email":"ops@ledgerly.test","password":"LedgerlyOpsDemo2026!"}'
```

The operations login issues an `ops` JWT. Owner account routes reject operations tokens; `/api/v1/ops/*` requires the reviewer role.

Open the Next.js dashboard at `http://localhost:3000`. Compose starts the production frontend and API together; for frontend development, use `cd frontend && npm run dev`. The sign-in page has separate owner registration/login and operations login entry points. The demo operations account is `ops@ledgerly.test` / `LedgerlyOpsDemo2026!`.

### Frontend pages

The UI has direct route URLs for each major screen. Sign in first; owner routes require an owner session and operations routes require the operations demo session.

- Authentication: `/login`, `/register`
- Owner: `/business/overview`, `/business/account`, `/business/account/{id}`, `/business/activity`, `/business/transactions`, `/business/transactions/{id}`, `/business/cards`, `/business/payments`, `/business/payments/{id}`, `/business/received`, `/business/received/{id}`, `/business/flow`, `/business/statement`, `/business/connections`
- Operations (read-only): `/operations/overview`, `/operations/businesses`, `/operations/businesses/{id}`, `/operations/accounts`, `/operations/accounts/{id}`, `/operations/transactions`, `/operations/transactions/{id}`, `/operations/cards`, `/operations/cards/{id}`, `/operations/payments`, `/operations/payments/{id}`, `/operations/users`, `/operations/users/{id}`, `/operations/reconciliation`, `/operations/investigations`, `/operations/webhooks`, `/operations/external-records`, `/operations/audit`

## Plaid Sandbox import

Set `PLAID_CLIENT_ID`, `PLAID_SECRET`, `PLAID_ENCRYPTION_KEY` (base64-encoded 32-byte key), and optional `PLAID_WEBHOOK_URL` in `.env`. Plaid integration routes create Sandbox Link tokens, exchange the Link public token, and import external transactions. Plaid imports never fund or debit the Ledgerly ledger. No credentials are supplied, so live Sandbox verification remains outstanding.

## Stripe sandbox funding

Set `STRIPE_SECRET_KEY` and `STRIPE_WEBHOOK_SECRET` in `.env` using Stripe test-mode credentials. Create a PaymentIntent:

```bash
curl -X POST http://localhost:8080/api/v1/accounts/ACCOUNT_UUID/funding/stripe/payment-intents \
 -H "Authorization: Bearer $TOKEN" \
 -H "Idempotency-Key: stripe-fund-demo-001" \
 -H "Content-Type: application/json" \
 -d '{"amount_cents":50000}'
```

Confirm the returned `client_secret` using Stripe.js and a Stripe test payment method. Only a verified `payment_intent.succeeded` webhook credits the ledger. The webhook endpoint is `/api/v1/webhooks/stripe` and supports `payment_intent.succeeded` and `payment_intent.payment_failed`.

Stripe test credentials and a real test webhook have not been supplied or verified in this worktree.

## List accounts

```bash
curl http://localhost:8080/api/v1/accounts -H "Authorization: Bearer $TOKEN"
```

## Simulate $500 funding (50,000 cents)

```bash
curl -X POST http://localhost:8080/api/v1/accounts/ACCOUNT_UUID/fund \
 -H "Authorization: Bearer $TOKEN" \
 -H "Idempotency-Key: initial-funding-001" \
 -H "Content-Type: application/json" \
 -d '{"amount_cents":50000}'
```

Retrying with the same key and payload returns the original journal. Reusing the key with a different request returns HTTP 409.

## Financial assumptions and limitations

- Registration atomically creates a user, business, owner membership, USD account, and customer liability ledger.
- The demo funding endpoint is simulated; the separate Stripe PaymentIntent path uses test mode when configured. Neither moves real money.
- Balances derive from immutable posted journal entries. The initial funding model debits platform bank cash and credits customer liability.
- All money uses integer cents. Card events and outbound payment status changes are simulated. Plaid records are separate from the internal ledger; reconciliation matches exact cents, currency, and date and must be reviewed.
- Development credentials are not for production.
