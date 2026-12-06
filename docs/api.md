# API overview

Base URL: `http://localhost:8080/api/v1`. Authenticated APIs require `Authorization: Bearer <access_token>`. JSON request and response bodies use integer cents and USD.

## Authentication

| Method | Path | Purpose |
|---|---|---|
| POST | `/auth/register` | Register owner and atomically create business/account/ledger |
| POST | `/auth/login` | Owner login |
| POST | `/auth/ops-login` | Operations demo login |

## Accounts (owner role)

| Method | Path | Purpose |
|---|---|---|
| GET | `/accounts` | List own accounts |
| GET | `/accounts/{accountID}/balance` | Backend-derived ledger, holds, and available balance |
| GET | `/accounts/{accountID}/transactions` | Latest 100 posted ledger transactions |
| GET | `/accounts/{accountID}/transactions/{transactionID}` | Fetch one posted transaction after verifying account ownership |
| POST | `/accounts/{accountID}/fund` | Simulated funding; requires `Idempotency-Key` and `amount_cents` |
| GET / POST | `/accounts/{accountID}/cards` | List or create a simulated card |
| POST | `/accounts/{accountID}/cards/{cardID}/authorize` | Simulate authorization; request includes `provider_event_id`, `merchant`, `amount_cents` |
| GET | `/accounts/{accountID}/card-transactions` | List card events/transactions |
| POST | `/accounts/{accountID}/card-transactions/{transactionID}/settle` | Settle using event ID and amount |
| POST | `/accounts/{accountID}/card-transactions/{transactionID}/reverse` | Reverse a settled transaction using event ID |
| POST | `/accounts/{accountID}/card-transactions/{transactionID}/cancel` | Cancel an authorization and release its hold before settlement |
| GET / POST | `/accounts/{accountID}/payments` | List or initiate a simulated outbound payment |
| POST | `/accounts/{accountID}/payments/{paymentID}/complete` | Simulate provider completion event |
| POST | `/accounts/{accountID}/payments/{paymentID}/fail` | Fail a pending payment and release its reservation |
| POST | `/accounts/{accountID}/payments/{paymentID}/return` | Simulate return and create compensating journal |
| POST | `/accounts/{accountID}/funding/stripe/payment-intents` | Create Stripe test-mode funding PaymentIntent |
| POST | `/webhooks/stripe` | Verify and process Stripe webhook events |

## Operations reviewer (ops role)

| Method | Path | Purpose |
|---|---|---|
| GET | `/ops/overview` | Cross-business counts, open cases, and failed webhooks |
| GET | `/ops/businesses`, `/ops/accounts` | Browse businesses and derived account balances |
| GET | `/ops/transactions`, `/ops/cards`, `/ops/payments` | Inspect posted journals and simulated lifecycle events |
| GET | `/ops/webhooks`, `/ops/external-transactions` | Inspect provider event records and Plaid imports |
| POST | `/ops/reconciliation/runs` | Compare imported posted bank activity with ledger debits |
| GET | `/ops/reconciliation/cases` | Review persisted findings |
| POST | `/ops/reconciliation/cases/{caseID}/resolve` | Resolve an open case with required notes and audit entry |
| GET | `/ops/audit` | Review reviewer actions |

## Plaid (owner role)

| Method | Path | Purpose |
|---|---|---|
| POST | `/accounts/{accountID}/plaid/link-token` | Create a Plaid Sandbox Link token |
| POST | `/accounts/{accountID}/plaid/exchange` | Exchange Link public token and import linked accounts |
| GET | `/accounts/{accountID}/plaid/items` | List linked Plaid Sandbox items and their external accounts |
| POST | `/accounts/{accountID}/plaid/items/{itemID}/sync` | Sync imported additions, modifications, and removals |
| GET | `/accounts/{accountID}/plaid/transactions` | List imported external records, separate from internal ledger |

## Provider setup (owner role)

| Method | Path | Purpose |
|---|---|---|
| GET | `/integrations/status` | Return configured/missing flags for required sandbox keys; never returns key values |

Owner routes enforce account membership. `/ops/*` requires the separate ops role. Stripe webhook signature verification is independent of user authentication.
