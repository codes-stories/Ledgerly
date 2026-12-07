# Financial model

Ledgerly is an engineering assessment simulation, not a bank or a money movement service. It uses fictional customers, USD, and signed integer cents. PostgreSQL is authoritative.

## Ledger accounts

- `SYS_BANK_CASH_USD` is a platform asset control account.
- Each customer account has a liability ledger account representing funds owed to that customer.
- A posted journal must have at least one debit and credit, balanced separately by currency. The database posting trigger rejects unbalanced journals.
- Posted journal transactions and their entries cannot be edited. A correction is a new compensating journal.

## Posting examples

Funding $500 (simulated):

- Debit platform cash $500.
- Credit customer liability $500.

Card settlement $65:

- Debit customer liability $65.
- Credit platform cash $65.

Card reversal $65:

- Debit platform cash $65.
- Credit customer liability $65.

## Balances and holds

Ledger balance is the signed balance of posted customer liability entries, using the liability's credit normal balance. Active card authorization holds are stored separately and do not post to the ledger.

`available_balance_cents = ledger_balance_cents - sum(active account_holds.amount)`

An authorization reserves funds. Settlement releases its full authorization hold and posts only the settlement amount. In the assessment example, $80 authorized / $65 settled results in a $65 ledger debit and no remaining hold. Reversal posts a separate $65 compensating journal.

## Simulated versus external activity

- Demo funding and all card events are internal simulations.
- Outbound payments use an internal provider simulator and do not transfer real funds.
- Stripe PaymentIntents use test mode when configured. The ledger is credited only by verified `payment_intent.succeeded` webhooks.
- Plaid uses Sandbox APIs when configured. Imported transactions are external observations and never post to the internal ledger.
- Operations reconciliation matches exact cents, currency, and day; a one-cent/one-day near match is surfaced as a reviewer discrepancy. Findings are inspection-only: the operations role is strictly read-only and cannot resolve cases or edit or silently correct historical entries.
- Cancelling an authorized card transaction releases the hold and does not create a ledger posting. A failed pending payout releases its hold and does not create a ledger posting. Neither operation deletes prior event history.
