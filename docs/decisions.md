# Decision log

## 2026-12-05 — Initial architecture
- Chose Track 3 (Neobank) because its ledger, idempotency and reconciliation workflows demonstrate backend engineering depth.
- Chose a Go modular monolith to maximize delivery reliability in the 48-hour trial.
- Chose PostgreSQL as the financial source of truth; Redis is deferred until a measured need exists.
- Chose integer cents and USD-only scope to avoid floating-point and multi-currency complexity.
- Card lifecycle events will be simulated internally; Stripe sandbox will support funding/payment events and Plaid sandbox will provide external transaction records.
- Phase 1 creates the foundation and health/readiness endpoints; authentication and financial posting arrive in later phases.
