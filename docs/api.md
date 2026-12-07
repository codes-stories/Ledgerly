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
| GET | `/accounts/{accountID}/payments/received` | List completed payments where this account is the receiver |
| GET | `/accounts/{accountID}/payments/{paymentID}/settlement` | Settlement detail: totals, settlements, returns, tax/fee applicability |
| POST | `/accounts/{accountID}/payments/{paymentID}/settlements/preview` | Preview a receiver settlement (`settlement_amount_cents`, optional `return_amount_cents`) |
| POST | `/accounts/{accountID}/payments/{paymentID}/settlements` | Record a receiver settlement; requires `Idempotency-Key` (8–128 chars) |
| POST | `/accounts/{accountID}/payments/{paymentID}/complete` | Simulate provider completion event |
| POST | `/accounts/{accountID}/payments/{paymentID}/fail` | Fail a pending payment and release its reservation |
| POST | `/accounts/{accountID}/payments/{paymentID}/return` | Simulate return and create compensating journal (blocked after settlement history exists) |
| GET | `/accounts/{accountID}/financial-flow` | Read-only account flow graph (nodes, edges, totals) |
| GET | `/accounts/{accountID}/payments/{paymentID}/flow` | Read-only payment flow graph |
| GET | `/accounts/{accountID}/transactions/{transactionID}/flow` | Read-only transaction flow graph |
| POST | `/accounts/{accountID}/funding/stripe/payment-intents` | Create Stripe test-mode funding PaymentIntent |
| POST | `/webhooks/stripe` | Verify and process Stripe webhook events |

### Receiver settlement model

Settlement uses `retained_allocation`: the receiver allocates funds already held; the settlement never re-debits the receiver. Any unsettled remainder can be returned to the sender through a compensating journal (`payment_returns`). `settled_amount + returned_amount` can never exceed the payment amount (DB constraint). Over-settlement returns 422, duplicate `Idempotency-Key` with a different body returns 409, non-receiver access returns 403/404. Provider `/return` is rejected with 409 once settlement history exists.

## Operations reviewer (ops role)

The ops role is **read-only**: every mutation (`POST`/`PUT`/`PATCH`/`DELETE`) under `/ops/*` returns 403.

| Method | Path | Purpose |
|---|---|---|
| GET | `/ops/overview` | Cross-business counts, open cases, and failed webhooks |
| GET | `/ops/businesses`, `/ops/accounts` | Browse businesses and derived account balances |
| GET | `/ops/transactions`, `/ops/cards`, `/ops/payments` | Inspect posted journals and simulated lifecycle events |
| GET | `/ops/transactions/{transactionID}` | Journal detail: entries, related payment/return/settlement, relationships, event history |
| GET | `/ops/payments/{paymentID}` | Payment detail with settlements, returns and relationships |
| GET | `/ops/settlements` | Legacy settlement review queue plus receiver settlements (read-only) |
| GET | `/ops/users?q=` | User financial explorer search (email, name, business, account number, payment/journal reference); account numbers masked |
| GET | `/ops/users/{userID}` | User identity, businesses and lifetime totals |
| GET | `/ops/users/{userID}/accounts` | User accounts with masked numbers and balances |
| GET | `/ops/users/{userID}/transactions` | Unified journal/payment/settlement/return/card history |
| GET | `/ops/users/{userID}/financial-flow` | Read-only user flow graph |
| GET | `/ops/payments/{paymentID}/flow` | Read-only payment flow graph |
| GET | `/ops/transactions/{transactionID}/flow` | Read-only transaction flow graph |
| GET | `/ops/webhooks`, `/ops/external-transactions` | Inspect provider event records and Plaid imports |
| GET | `/ops/reconciliation/runs` | Recent reconciliation runs with per-classification summaries including matched counts (read-only) |
| GET | `/ops/reconciliation/cases` | Review persisted findings (read-only) |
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

Owner routes enforce account membership. `/ops/*` requires the separate ops role and rejects all mutations with 403 (read-only). Stripe webhook signature verification is independent of user authentication.
