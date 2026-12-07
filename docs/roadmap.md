# Implementation roadmap

Updated 2026-12-05. Phases remain sequential; a phase is marked complete only after its acceptance checks run.

| Phase | Status | Current gap / next work |
|---|---|---|
| 1. Foundation | Complete | Compose, PostgreSQL 16, migrations, Go API, readiness, and standalone Next.js frontend verified locally. |
| 2. Auth and ledger | Complete | Owner and demo operations login, signed role claims, owner-only account routes, transaction history, derived balances, idempotent simulated funding, and concurrent balanced-funding integration test. |
| 3. Card lifecycle | Complete | Internal cards, active holds, state transitions, partial settlements, compensating reversals, duplicate provider event checks, and mandatory scenario integration test. |
| 4. Outbound payments | Complete | Internal simulator, idempotent requests/events, available-funds reservation, completion posting, compensating returns, and PostgreSQL lifecycle tests. |
| 5. Stripe sandbox | Implemented; sandbox verification pending | Official stripe-go v87 PaymentIntents, verified success/failure webhooks, event persistence/deduplication, and signed mock integration test. No credentials for live sandbox verification. |
| 6. Plaid sandbox | Implemented; sandbox verification pending | Official SDK Sandbox Link/exchange, AES-GCM access-token storage, sync additions/changes/removals, separate external records, and PostgreSQL-backed provider tests. No Plaid credentials supplied. |
| 7. Operations backend | Implemented; deeper verification pending | Ops role protected cross-business reads, reconciliation cases, and audit entries. The operations role is strictly read-only (all non-GET `/ops/*` requests return 403), so findings are inspected but cannot be resolved over HTTP. Matching is exact cents/currency/date with a one-cent/one-day near-match review aid. |
| 8. Owner frontend | Implemented; credential-backed flows pending | API-backed owner login/registration, derived balances, recent activity, transaction detail, CSV statement, card freeze and event lifecycle, payment creation/tracking, Stripe Elements confirmation, Plaid Link, linked account list, and external transaction preview. |
| 9. Operations frontend | Core workflow implemented | Ops login, account/business browsing, activity tabs, read-only reconciliation findings, webhook/external records, and audit view. Advanced filters, pagination, and detailed investigation view remain. |
| 10. Verification | Core checks pass; credential checks pending | PostgreSQL-backed Go integration tests and vet pass; frontend lint/build pass. Full Compose images build and all services return HTTP 200 readiness checks. Ops login, role-protected overview, and read-only enforcement (403 on every ops mutation) smoke checks pass. Real Stripe/Plaid credential verification remains unavailable. |
| 11. Deployment/submission | Local package implemented | Docker Compose builds PostgreSQL, migrations, API, and standalone Next.js frontend together. Production hosting, HTTPS, and managed secret configuration remain deployment-environment work. |

## Initial gap analysis

The starting worktree contained Phase 1 backend infrastructure and part of Phase 2 owner registration/funding. Its frontend scaffold was deleted in the worktree and was recreated without restoring the deleted files. The first Go test run exposed a JWT import cycle, which was fixed. Work since then implemented the owner financial APIs, provider adapters, operations APIs, and dashboard screens described above.
