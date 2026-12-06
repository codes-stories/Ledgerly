# Decision and Implementation Log

## 2026-12-06 — Audit baseline and verification rules

- Established a 71% weighted baseline from implementation and existing test evidence, with provider end-to-end checks capped because Stripe/Plaid credentials are absent.
- Kept card issuing and outbound payout explicitly simulated, as there is no configured external issuer/payout provider in this repository.
- Prioritized state-machine correctness, exact money handling, and reconciliation tests ahead of visual changes.
- Preserved the existing modular monolith and PostgreSQL source of truth.
- Excluded the pre-existing unstaged Makefile deletion from all audit edits and commits.

## Existing architecture decisions (retained)

- Go/Chi modular monolith; PostgreSQL/pgx is authoritative.
- USD integer cents; posted journals are balanced, immutable, and corrected by compensating postings.
- Card holds are separate from ledger postings; available balance is posted customer liability minus active holds.
- Stripe is a test-mode funding provider; only verified success webhooks post funding.
- Plaid is an external data source only; imported rows do not post to customer ledgers.
- Card and payout lifecycle events use clearly identified internal simulators.
