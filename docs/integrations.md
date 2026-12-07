# Integrations

## Current status

Stripe test-mode PaymentIntent initiation and verified webhook processing are implemented. The owner dashboard includes Stripe Elements funding UI and a key setup checklist; it confirms test payments but reports ledger updates only after the verified webhook. Signed webhook integration tests pass, but no Stripe credentials or delivered sandbox events were available for real API verification. Plaid Sandbox Link/exchange/sync is implemented with encrypted access-token storage and PostgreSQL-backed provider tests; the owner dashboard embeds Plaid Link, lists connected accounts, supports sync, previews imported records, and shows the required key setup checklist. No Plaid credentials or live sandbox item were available. This application does not move real money.

Cards and outbound payments are internal event/provider simulators. They do not represent an external card issuer or payment rail.

## Add sandbox credentials later

Copy `.env.example` to `.env` if you have not already. Keep real secret values in that ignored local file, never in source control. After entering Stripe and Plaid Sandbox credentials, run `docker compose up --build -d`. The Connections panel reads a protected readiness endpoint and shows which required values are still missing; it never receives secret values. Stripe's publishable key is embedded at frontend build time, so rebuild Compose after changing it. Backend Stripe and Plaid secrets are read when the API starts.

For Stripe, configure `STRIPE_SECRET_KEY` with an `sk_test_` key, `STRIPE_WEBHOOK_SECRET` with the signing secret, and `NEXT_PUBLIC_STRIPE_PUBLISHABLE_KEY` with a `pk_test_` key. To receive local test events, run Stripe CLI forwarding to `http://localhost:8080/api/v1/webhooks/stripe` and use the CLI listener's webhook signing secret. The backend intentionally rejects live-mode Stripe secret keys.

For Plaid, configure the Sandbox `PLAID_CLIENT_ID` and `PLAID_SECRET`, plus `PLAID_ENCRYPTION_KEY` generated with `openssl rand -base64 32`. Restart the API after changing these values. The Plaid panel then enables the Sandbox Link flow.

## Stripe sandbox

The integration creates test-mode PaymentIntents for funding and credits a customer ledger only after a Stripe signature-verified successful webhook. The API accepts only an `sk_test_` secret key, and the UI accepts only a `pk_test_` publishable key. `payment_intent.succeeded` and `payment_intent.payment_failed` are supported. Webhook payloads are persisted and deduplicated. Configure `STRIPE_SECRET_KEY` and `STRIPE_WEBHOOK_SECRET` for the API, plus `NEXT_PUBLIC_STRIPE_PUBLISHABLE_KEY` at frontend build time. There are no Stripe credentials or real Stripe test events configured in the current worktree.

## Plaid sandbox

The integration uses the official Plaid Go SDK configured explicitly for Sandbox. It creates Link tokens, exchanges public tokens, encrypts access tokens at rest with AES-GCM, and imports additions/changes/removals through `/transactions/sync`. The browser loads Plaid Link using its official React client, then exchanges the returned public token through the API. Imported records remain separate from the internal ledger. No Plaid credentials or live sandbox item are configured.

Generate the local encryption key with `openssl rand -base64 32`; keep it outside source control. Configure the Plaid Sandbox client ID and secret in `.env`, start Compose, then use the owner Connections panel to open Plaid Link, exchange the token, and sync imported records. Link creation and token exchange are only available when the API credentials and encryption key are configured.

Operations reconciliation compares imported posted records to posted customer debits using exact amount in cents, currency, and calendar date as the automatic match. Near matches within a configurable tolerance (default one cent and one calendar day, `RECONCILIATION_TOLERANCE_CENTS`/`RECONCILIATION_TOLERANCE_DAYS`) are never silently matched: they are classified as findings — `amount_mismatch`, `date_mismatch`, `status_mismatch`, `duplicate_external`, `duplicate_internal`, `missing_internal` and `missing_external` — each with a summary that shows both sides of the comparison. Exact one-to-one matches are counted as `matched` in the run summary instead of being reported as findings. A completed run with its per-classification summary is persisted and readable at `GET /api/v1/ops/reconciliation/runs`; the API executes one run at startup when none exists so operators can inspect results without any mutation endpoint. This match is a review aid; it does not prove a bank transaction corresponds to a specific internal event when references are unavailable.

## Outbound adapter

Outbound payment states are driven by the internal `SimulatedProvider`; no external payout rail is integrated. Card authorization, settlement, and reversal also use the internal event simulator.
