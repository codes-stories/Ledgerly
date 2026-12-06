'use client';

import { FormEvent, useEffect, useState } from 'react';
import Link from 'next/link';
import IntegrationsPanel from './integrations-panel';
import { Account, APIRequest, DataTable, EmptyState, JsonRow, money, Notice, PageHeading, Panel, shortDate, StateBadge, StatCards, useApiObject, useApiRows, WorkspaceFrame, dollarsToCents } from './components';

type Balance = { ledger_balance_cents: number; active_holds_cents: number; available_balance_cents: number; currency: string };

export default function OwnerPages({ path, request, onLogout }: { path: string; request: APIRequest; onLogout: () => void }) {
  const accountList = useApiRows(request, '/api/v1/accounts/', 'accounts');
  const [accountID, setAccountID] = useState('');
  const [accountError, setAccountError] = useState('');
  const requestedAccountID = path.startsWith('/business/account/') ? path.split('/').filter(Boolean).at(-1) || '' : '';
  useEffect(() => {
    if (!accountList.rows.length) return;
    if (requestedAccountID && accountList.rows.some((row) => String(row.id) === requestedAccountID)) {
      setAccountID(requestedAccountID);
      return;
    }
    if (accountID) return;
    const stored = window.localStorage.getItem('ledgerly-account-id');
    const account = accountList.rows.find((row) => row.id === stored) || accountList.rows[0];
    if (account?.id) setAccountID(String(account.id));
  }, [accountList.rows, accountID, requestedAccountID]);
  const selected = accountList.rows.find((row) => row.id === accountID) as Account | undefined;
  const screen = ownerScreen(path);
  const title = selected?.account_number || 'Business account';
  return <WorkspaceFrame role="owner" title={title} onLogout={onLogout}>
    <PageHeading eyebrow="Business banking" title={screen.title} description={screen.description} action={accountList.rows.length > 1 ? <label className="account-picker">Account<select value={accountID} onChange={(event) => { setAccountID(event.target.value); window.localStorage.setItem('ledgerly-account-id', event.target.value); }} aria-label="Select account">{accountList.rows.map((row) => <option key={String(row.id)} value={String(row.id)}>{String(row.account_number)}</option>)}</select></label> : undefined} />
    <Notice message={accountList.error || accountError} error={Boolean(accountList.error || accountError)} />
    {accountList.loading && !selected ? <p className="muted">Loading your account…</p> : !selected ? <EmptyState title="No account found" detail="Your business account could not be loaded. Sign out and sign in again, or contact operations." /> : <OwnerScreen screen={screen.key} path={path} account={selected} request={request} onError={setAccountError} />}
  </WorkspaceFrame>;
}

function OwnerScreen({ screen, path, account, request, onError }: { screen: string; path: string; account: Account; request: APIRequest; onError: (value: string) => void }) {
  if (screen === 'account') return <AccountDetails account={account} request={request} />;
  if (screen === 'activity') return <Activity account={account} request={request} />;
  if (screen === 'transaction') return <TransactionDetails account={account} path={path} request={request} />;
  if (screen === 'cards') return <Cards account={account} request={request} onError={onError} />;
  if (screen === 'payments') return <Payments account={account} request={request} onError={onError} />;
  if (screen === 'payment-detail') return <PaymentDetails account={account} path={path} request={request} />;
  if (screen === 'statement') return <Statement account={account} request={request} />;
  if (screen === 'connections') return <IntegrationsPanel accountID={account.id} request={request} onRefresh={async () => {}} />;
  return <Overview account={account} request={request} />;
}

function Overview({ account, request }: { account: Account; request: APIRequest }) {
  const balance = useApiObject<Balance>(request, `/api/v1/accounts/${account.id}/balance`);
  const activity = useApiRows(request, `/api/v1/accounts/${account.id}/transactions`, 'transactions');
  const payments = useApiRows(request, `/api/v1/accounts/${account.id}/payments`, 'payments');
  const b = balance.data;
  return <>
    <Notice message={balance.error || activity.error || payments.error} error />
    <StatCards items={[
      { label: 'Available balance', value: b ? money(b.available_balance_cents, b.currency) : '—', note: 'Ready to spend or send', primary: true },
      { label: 'Ledger balance', value: b ? money(b.ledger_balance_cents, b.currency) : '—', note: 'Posted account activity' },
      { label: 'Pending holds', value: b ? money(b.active_holds_cents, b.currency) : '—', note: 'Reserved for pending activity' },
    ]} />
    <div className="dashboard-grid owner-overview-grid">
      <Panel title="Recent activity" description="Posted changes to the account balance" count={activity.rows.length}>
        <DataTable rows={activity.rows.slice(0, 6)} columns={[
          { key: 'description', label: 'Transaction', render: (row) => <Link className="detail-trigger" href={`/business/transactions/${row.id}`}>{String(row.description)}</Link> },
          { key: 'reference', label: 'Reference' }, { key: 'created_at', label: 'Date', render: (row) => shortDate(row.created_at) },
          { key: 'amount_cents', label: 'Amount', render: (row) => <span className={`amount ${String(row.direction)}`}>{row.direction === 'debit' ? '−' : '+'}{money(Number(row.amount_cents), String(row.currency || 'USD'))}</span> },
        ]} emptyTitle="No posted activity yet" emptyDetail="Fund the account to see the first balance entry." />
        <div className="panel-actions"><Link className="secondary compact" href="/business/transactions">View all activity</Link></div>
      </Panel>
      <Panel title="Account snapshot" description={account.account_number}>
        <dl className="detail-list"><dt>Business account</dt><dd>{account.account_number}</dd><dt>Status</dt><dd><StateBadge value={account.status} /></dd><dt>Currency</dt><dd>{account.currency}</dd></dl>
        <div className="quick-links"><Link href="/business/cards">Manage cards</Link><Link href="/business/payments">Send a payment</Link><Link href="/business/statement">Download statement</Link></div>
      </Panel>
    </div>
    <Panel title="Payments in progress" description="Outbound payments use Ledgerly's internal simulator" count={payments.rows.length}>
      <DataTable rows={payments.rows.slice(0, 5)} columns={[
        { key: 'recipient_name', label: 'Recipient' }, { key: 'reference', label: 'Reference' },
        { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
        { key: 'amount_cents', label: 'Amount', render: (row) => money(Number(row.amount_cents), String(row.currency || 'USD')) },
      ]} emptyTitle="No payments yet" emptyDetail="Payments you initiate will appear here." />
    </Panel>
  </>;
}

function AccountDetails({ account, request }: { account: Account; request: APIRequest }) {
  const balance = useApiObject<Balance>(request, `/api/v1/accounts/${account.id}/balance`);
  const b = balance.data;
  return <>
    <Notice message={balance.error} error />
    <StatCards items={[
      { label: 'Available balance', value: b ? money(b.available_balance_cents, b.currency) : '—', primary: true },
      { label: 'Ledger balance', value: b ? money(b.ledger_balance_cents, b.currency) : '—' },
      { label: 'Pending holds', value: b ? money(b.active_holds_cents, b.currency) : '—' },
    ]} />
    <Panel title="Account details" description="Account ownership and currency">
      <dl className="detail-list"><dt>Account number</dt><dd>{account.account_number}</dd><dt>Account ID</dt><dd className="mono">{account.id}</dd><dt>Business ID</dt><dd className="mono">{account.business_id}</dd><dt>Status</dt><dd><StateBadge value={account.status} /></dd><dt>Currency</dt><dd>{account.currency}</dd></dl>
    </Panel>
  </>;
}

function Activity({ account, request }: { account: Account; request: APIRequest }) {
  const resource = useApiRows(request, `/api/v1/accounts/${account.id}/transactions`, 'transactions');
  return <Panel title="Posted transactions" description="Every row reflects a posted journal entry affecting this account." count={resource.rows.length}>
    <Notice message={resource.error} error />
    <DataTable rows={resource.rows} columns={[
      { key: 'description', label: 'Description', render: (row) => <Link className="detail-trigger" href={`/business/transactions/${row.id}`}>{String(row.description)}</Link> },
      { key: 'transaction_type', label: 'Type', render: (row) => String(row.transaction_type).replaceAll('_', ' ') },
      { key: 'reference', label: 'Reference' }, { key: 'created_at', label: 'Date', render: (row) => shortDate(row.created_at) },
      { key: 'amount_cents', label: 'Amount', render: (row) => <span className={`amount ${String(row.direction)}`}>{row.direction === 'debit' ? '−' : '+'}{money(Number(row.amount_cents), String(row.currency || account.currency))}</span> },
    ]} emptyTitle="No transactions yet" emptyDetail="Your posted funding, settlements, and payments will appear here." />
  </Panel>;
}

function TransactionDetails({ account, path, request }: { account: Account; path: string; request: APIRequest }) {
  const id = path.split('/').filter(Boolean).at(-1);
  const resource = useApiObject<JsonRow>(request, id ? `/api/v1/accounts/${account.id}/transactions/${encodeURIComponent(id)}` : '');
  const row = resource.data;
  return <>
    <Link className="back-link" href="/business/transactions">← Back to transactions</Link>
    <Panel title={row ? String(row.description) : 'Transaction details'} description="Details from your posted account activity">
      <Notice message={resource.error} error />
      {resource.loading ? <p className="muted">Loading transaction…</p> : row ? <dl className="detail-list"><dt>Amount</dt><dd>{row.direction === 'debit' ? '−' : '+'}{money(Number(row.amount_cents), String(row.currency || account.currency))}</dd><dt>Transaction type</dt><dd>{String(row.transaction_type).replaceAll('_', ' ')}</dd><dt>Reference</dt><dd className="mono">{String(row.reference)}</dd><dt>Status</dt><dd><StateBadge value="posted" /></dd><dt>Posted</dt><dd>{shortDate(row.created_at)}</dd><dt>Direction</dt><dd>{String(row.direction)}</dd></dl> : <EmptyState title="Transaction not found" detail={resource.error || 'This transaction may not belong to your account.'} />}
    </Panel>
  </>;
}

function Cards({ account, request, onError }: { account: Account; request: APIRequest; onError: (value: string) => void }) {
  const cards = useApiRows(request, `/api/v1/accounts/${account.id}/cards/`, 'cards');
  const events = useApiRows(request, `/api/v1/accounts/${account.id}/card-transactions`, 'card_transactions');
  const [message, setMessage] = useState('');
  const [busy, setBusy] = useState(false);
  const [localError, setLocalError] = useState('');
  const mutate = async (action: () => Promise<unknown>, success: string) => {
    setBusy(true); setLocalError(''); setMessage('');
    try { await action(); setMessage(success); cards.reload(); events.reload(); }
    catch (cause) { const detail = (cause as Error).message; setLocalError(detail); onError(detail); }
    finally { setBusy(false); }
  };
  const createCard = () => mutate(() => request(`/api/v1/accounts/${account.id}/cards/`, { method: 'POST', body: '{}' }), 'Demo card created.');
  const setCardState = (card: JsonRow) => {
    const action = card.status === 'active' ? 'freeze' : 'unfreeze';
    return mutate(() => request(`/api/v1/accounts/${account.id}/cards/${card.id}/${action}`, { method: 'POST', body: '{}' }), action === 'freeze' ? 'Card frozen.' : 'Card unfrozen.');
  };
  const authorize = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const formElement = event.currentTarget;
    const form = new FormData(formElement);
    try {
      const cents = dollarsToCents(String(form.get('amount')));
      await mutate(() => request(`/api/v1/accounts/${account.id}/cards/${form.get('card_id')}/authorize`, { method: 'POST', body: JSON.stringify({ provider_event_id: `auth-${crypto.randomUUID()}`, merchant: String(form.get('merchant')), amount_cents: cents }) }), 'Authorization event recorded.');
      formElement.reset();
    } catch (cause) { setLocalError((cause as Error).message); }
  };
  const settle = async (transaction: JsonRow, amount: string) => {
    try {
      const cents = dollarsToCents(amount);
      await mutate(() => request(`/api/v1/accounts/${account.id}/card-transactions/${transaction.id}/settle`, { method: 'POST', body: JSON.stringify({ provider_event_id: `settle-${crypto.randomUUID()}`, amount_cents: cents }) }), 'Settlement posted and hold released.');
    } catch (cause) { setLocalError((cause as Error).message); }
  };
  const reverse = (transaction: JsonRow) => mutate(() => request(`/api/v1/accounts/${account.id}/card-transactions/${transaction.id}/reverse`, { method: 'POST', body: JSON.stringify({ provider_event_id: `reverse-${crypto.randomUUID()}` }) }), 'Reversal posted as a compensating entry.');
  const activeCards = cards.rows.filter((card) => card.status === 'active');
  return <>
    <Notice message={localError || cards.error || events.error} error /><Notice message={message} />
    <Panel title="Business cards" description="Simulated cards. Freeze or unfreeze access and review transaction events." count={cards.rows.length} action={<button className="primary compact" disabled={busy} onClick={createCard}>Create demo card</button>}>
      {cards.rows.length ? <div className="card-list">{cards.rows.map((card) => <article className="owner-card" key={String(card.id)}><span className="provider-icon">▦</span><div><b>Ledgerly business card</b><small>•••• {String(card.last4)} · {String(card.status)}</small></div><StateBadge value={card.status} /><button className="secondary compact" disabled={busy} onClick={() => setCardState(card)}>{card.status === 'active' ? 'Freeze' : 'Unfreeze'}</button></article>)}</div> : <EmptyState title="No cards yet" detail="Create a demo card to begin reviewing authorizations and settlement events." />}
    </Panel>
    {activeCards.length > 0 && <Panel title="Simulate authorization" description="This internal simulator creates a hold; it is not connected to a card network."><form className="form-grid" onSubmit={authorize}><label>Card<select name="card_id">{activeCards.map((card) => <option key={String(card.id)} value={String(card.id)}>•••• {String(card.last4)}</option>)}</select></label><label>Merchant<input name="merchant" maxLength={120} required placeholder="Northstar Market" /></label><label>Amount (USD)<input name="amount" inputMode="decimal" required placeholder="80.00" /></label><button className="primary" disabled={busy}>Authorize funds</button></form></Panel>}
    <Panel title="Card event history" description="Pending holds reduce available balance; partial settlement releases the full hold." count={events.rows.length}>
      <DataTable rows={events.rows} columns={[
        { key: 'merchant', label: 'Merchant' }, { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
        { key: 'authorized_amount_cents', label: 'Authorized', render: (row) => money(Number(row.authorized_amount_cents), String(row.currency || account.currency)) },
        { key: 'settled_amount_cents', label: 'Settled', render: (row) => money(Number(row.settled_amount_cents), String(row.currency || account.currency)) },
        { key: 'active_hold_cents', label: 'Active hold', render: (row) => money(Number(row.active_hold_cents), String(row.currency || account.currency)) },
        { key: 'actions', label: 'Action', render: (row) => row.status === 'authorized' ? <SettleControl busy={busy} onSettle={(amount) => settle(row, amount)} /> : row.status === 'settled' ? <button className="text-button" disabled={busy} onClick={() => reverse(row)}>Reverse</button> : '—' },
      ]} emptyTitle="No card events" emptyDetail="Card authorizations and settlement events will be listed here." />
    </Panel>
  </>;
}

function SettleControl({ busy, onSettle }: { busy: boolean; onSettle: (amount: string) => void }) {
  const [amount, setAmount] = useState('');
  return <form className="settle-control" onSubmit={(event) => { event.preventDefault(); onSettle(amount); }}><input aria-label="Settlement amount in dollars" value={amount} onChange={(event) => setAmount(event.target.value)} placeholder="65.00" inputMode="decimal" required /><button className="text-button" disabled={busy}>Settle</button></form>;
}

function Payments({ account, request, onError }: { account: Account; request: APIRequest; onError: (value: string) => void }) {
  const payments = useApiRows(request, `/api/v1/accounts/${account.id}/payments`, 'payments');
  const [message, setMessage] = useState('');
  const [localError, setLocalError] = useState('');
  const [busy, setBusy] = useState(false);
  const create = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const form = event.currentTarget;
    const data = new FormData(form);
    setBusy(true); setMessage(''); setLocalError('');
    try {
      const amount = dollarsToCents(String(data.get('amount')));
      await request(`/api/v1/accounts/${account.id}/payments`, { method: 'POST', headers: { 'Idempotency-Key': `payment-${crypto.randomUUID()}` }, body: JSON.stringify({ recipient_name: String(data.get('recipient')), recipient_account_mask: String(data.get('mask')), amount_cents: amount }) });
      setMessage('Payment created and funds reserved.');
      form.reset(); payments.reload();
    } catch (cause) { const detail = (cause as Error).message; setLocalError(detail); onError(detail); }
    finally { setBusy(false); }
  };
  const changeStatus = async (payment: JsonRow, action: 'complete' | 'return') => {
    const label = action === 'complete' ? 'complete this simulated payment' : 'record a return for this payment';
    if (!window.confirm(`Confirm you want to ${label}?`)) return;
    setBusy(true); setLocalError(''); setMessage('');
    try {
      await request(`/api/v1/accounts/${account.id}/payments/${payment.id}/${action}`, { method: 'POST', body: JSON.stringify({ provider_event_id: `${action}-${crypto.randomUUID()}` }) });
      setMessage(action === 'complete' ? 'Payment completed.' : 'Payment returned with a compensating ledger entry.');
      payments.reload();
    } catch (cause) { const detail = (cause as Error).message; setLocalError(detail); onError(detail); }
    finally { setBusy(false); }
  };
  return <>
    <Notice message={localError || payments.error} error /><Notice message={message} />
    <Panel title="Send a payment" description="The internal provider simulator reserves available funds until the payment completes or returns."><form className="form-grid" onSubmit={create}><label>Recipient name<input name="recipient" maxLength={120} required placeholder="Northstar Supply Co." /></label><label>Recipient account ending<input name="mask" maxLength={32} required placeholder="•••• 1842" /></label><label>Amount (USD)<input name="amount" inputMode="decimal" required placeholder="125.00" /></label><button className="primary" disabled={busy}>Review and reserve</button></form></Panel>
    <Panel title="Payment history" description="Provider status events and ledger postings are recorded for each payment." count={payments.rows.length}><DataTable rows={payments.rows} columns={[
      { key: 'recipient_name', label: 'Recipient', render: (row) => <Link className="detail-trigger" href={`/business/payments/${row.id}`}>{String(row.recipient_name)}</Link> }, { key: 'reference', label: 'Payment reference' },
      { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
      { key: 'amount_cents', label: 'Amount', render: (row) => money(Number(row.amount_cents), String(row.currency || account.currency)) },
      { key: 'created_at', label: 'Created', render: (row) => shortDate(row.created_at) },
      { key: 'actions', label: 'Simulator event', render: (row) => row.status === 'pending' ? <button className="text-button" disabled={busy} onClick={() => changeStatus(row, 'complete')}>Complete</button> : row.status === 'completed' ? <button className="text-button" disabled={busy} onClick={() => changeStatus(row, 'return')}>Record return</button> : '—' },
    ]} emptyTitle="No payments yet" emptyDetail="Payments created for this account will appear here." /></Panel>
  </>;
}

function PaymentDetails({ account, path, request }: { account: Account; path: string; request: APIRequest }) {
  const resource = useApiRows(request, `/api/v1/accounts/${account.id}/payments`, 'payments');
  const id = path.split('/').filter(Boolean).at(-1);
  const payment = resource.rows.find((row) => String(row.id) === id);
  return <><Link className="back-link" href="/business/payments">← Back to payments</Link><Panel title={payment ? String(payment.recipient_name) : 'Payment details'} description="Outbound payment status and linked references">
    <Notice message={resource.error} error />
    {resource.loading ? <p className="muted">Loading payment…</p> : payment ? <dl className="detail-list"><dt>Recipient</dt><dd>{String(payment.recipient_name)}</dd><dt>Account ending</dt><dd>{String(payment.recipient_account_mask)}</dd><dt>Amount</dt><dd>{money(Number(payment.amount_cents), String(payment.currency || account.currency))}</dd><dt>Status</dt><dd><StateBadge value={payment.status} /></dd><dt>Reference</dt><dd className="mono">{String(payment.reference)}</dd><dt>Provider</dt><dd>Internal simulator</dd><dt>Created</dt><dd>{shortDate(payment.created_at)}</dd><dt>Reserved funds</dt><dd>{money(Number(payment.active_hold_cents || 0), String(payment.currency || account.currency))}</dd></dl> : <EmptyState title="Payment not found" detail="This payment may not belong to your account or may be outside recent history." />}
  </Panel></>;
}

function Statement({ account, request }: { account: Account; request: APIRequest }) {
  const transactions = useApiRows(request, `/api/v1/accounts/${account.id}/transactions`, 'transactions');
  const balance = useApiObject<Balance>(request, `/api/v1/accounts/${account.id}/balance`);
  const download = () => {
    const lines = ['date,reference,type,description,direction,amount_cents,currency', ...transactions.rows.map((row) => [row.created_at, row.reference, row.transaction_type, `"${String(row.description || '').replaceAll('"', '""')}"`, row.direction, row.amount_cents, row.currency].join(','))];
    const url = URL.createObjectURL(new Blob([lines.join('\n')], { type: 'text/csv;charset=utf-8' }));
    const anchor = document.createElement('a'); anchor.href = url; anchor.download = `ledgerly-${account.account_number}-statement.csv`; anchor.click(); URL.revokeObjectURL(url);
  };
  return <>
    <StatCards items={[{ label: 'Ledger balance', value: balance.data ? money(balance.data.ledger_balance_cents, balance.data.currency) : '—', primary: true }, { label: 'Available balance', value: balance.data ? money(balance.data.available_balance_cents, balance.data.currency) : '—' }, { label: 'Pending holds', value: balance.data ? money(balance.data.active_holds_cents, balance.data.currency) : '—' }]} />
    <Panel title="Account statement" description={`Posted activity for ${account.account_number}. Amounts remain in integer cents in the source ledger.`} count={transactions.rows.length} action={<button className="primary compact" disabled={!transactions.rows.length} onClick={download}>Download CSV</button>}>
      <Notice message={transactions.error || balance.error} error />
      <DataTable rows={transactions.rows} columns={[{ key: 'created_at', label: 'Date', render: (row) => shortDate(row.created_at) }, { key: 'description', label: 'Description' }, { key: 'reference', label: 'Reference' }, { key: 'amount_cents', label: 'Amount', render: (row) => <span className={`amount ${String(row.direction)}`}>{row.direction === 'debit' ? '−' : '+'}{money(Number(row.amount_cents), String(row.currency || account.currency))}</span> }]} emptyTitle="No statement activity" emptyDetail="Posted ledger transactions will appear here." />
    </Panel>
  </>;
}

function ownerScreen(path: string) {
  if (path.startsWith('/business/account')) return { key: 'account', title: 'Account details', description: 'Your account status and server-calculated balances.' };
  if (path === '/business/transactions' || path === '/business/activity') return { key: 'activity', title: 'Transaction history', description: 'Inspect posted activity and follow the reference behind every balance change.' };
  if (path.startsWith('/business/transactions/')) return { key: 'transaction', title: 'Transaction details', description: 'Inspect the posted entry and its reference.' };
  if (path === '/business/cards') return { key: 'cards', title: 'Card management', description: 'Review card events, holds, settlements, and reversals.' };
  if (path.startsWith('/business/payments/')) return { key: 'payment-detail', title: 'Payment details', description: 'Inspect recipient, status, reserved amount, and payment references.' };
  if (path === '/business/payments') return { key: 'payments', title: 'Payments', description: 'Create and track outbound payments through the internal simulator.' };
  if (path === '/business/statement') return { key: 'statement', title: 'Account statement', description: 'Review and download posted account activity.' };
  if (path === '/business/connections') return { key: 'connections', title: 'Sandbox connections', description: 'Configure test funding and import external bank activity.' };
  return { key: 'overview', title: 'Business overview', description: 'Your available funds and recent account activity.' };
}
