# Ledgerly Implementation Roadmap

Audit date: 2026-12-06. Status is based on repository evidence; credential-dependent sandbox verification is explicitly separated from implementation.

| Phase | Priority | Status at audit start | Remaining work / acceptance criteria |
|---|---|---|---|
| 1. Foundation and infrastructure | P1 | Mostly complete | Verify clean Compose build, readiness, migrations; improve structured request/error logging and deployment/env docs. |
| 2. Authentication and ledger | P1 | Mostly complete | Verify ownership/role HTTP behavior, posting immutability and request conflict cases; ensure financial actions have audit evidence. |
| 3. Card lifecycle | P1 | In progress | Cancellation is implemented and concurrent duplicate settlement is tested; add conflicting event coverage and rerun full suite. |
| 4. Outbound payments | P1 | In progress | Failed state releases reservation; concurrent completion is tested; verify failure/return event conflicts and full suite. |
| 5. Stripe sandbox | P1 | Implemented; live verification blocked | Keep signed webhook tests; document Stripe CLI/test card reproduction; verify only when operator credentials are configured. |
| 6. Plaid sandbox | P1 | Implemented; live verification blocked | Review exact currency conversion; verify account and transaction cursor behavior; live test blocked on credentials. |
| 7. Reconciliation and operations backend | P1 | In progress | Exact and one-cent/one-day matching, duplicate external and status/missing findings are integration-tested; complete broader duplicate-internal/resolution coverage. |
| 8. Business owner frontend | P2 | Implemented; browser unverified | Validate end-to-end owner account, funding, card, payment and statement workflows; ensure errors/loading states. |
| 9. Operations frontend | P2 | Implemented; browser unverified | Validate read-only reconciliation results/detail, webhook and audit screens against realistic records. |
| 10. Testing and financial verification | P1 | Partial | Run all PostgreSQL integration tests, race/concurrent transition tests, build/lint/vet, Compose and direct API smoke tests. |
| 11. Deployment and submission | P2 | Local only | Final docs, demo path and known limitations. Production deployment/HTTPS requires a deployment target and secrets. |

## Execution sequence

1. Core correctness gaps addressed: Plaid amount handling now converts once at the provider boundary to `shopspring/decimal` with an integer-cents test; card/payment terminal transitions (cancel, failure, return) are implemented and integration-tested; reconciliation query behavior is integration-tested.
2. Add database and service tests for each behavior before calling it complete.
3. Run full Go/PostgreSQL, frontend, migration and Compose checks.
4. Update final verification from actual tool output. Do not convert unavailable provider credentials into a success claim.
