'use client';

import { FormEvent, useEffect, useState } from 'react';
import Link from 'next/link';
import IntegrationsPanel from './integrations-panel';
import { FlowSection } from './financial-flow';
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
  if (screen === 'received') return <ReceivedPayments account={account} request={request} />;
  if (screen === 'received-detail') return <ReceivedDetail account={account} path={path} request={request} onError={onError} />;
  if (screen === 'flow') return <AccountFlow account={account} request={request} />;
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
    {id && <FlowSection request={request} path={`/api/v1/accounts/${account.id}/transactions/${encodeURIComponent(id)}/flow`} title="Transaction flow" description="The journal entry in context: related payments, settlements and returns." />}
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
  const cancel = (transaction: JsonRow) => mutate(() => request(`/api/v1/accounts/${account.id}/card-transactions/${transaction.id}/cancel`, { method: 'POST', body: JSON.stringify({ provider_event_id: `cancel-${crypto.randomUUID()}` }) }), 'Authorization cancelled and hold released.');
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
        { key: 'actions', label: 'Action', render: (row) => row.status === 'authorized' ? <div className="card-event-actions"><SettleControl busy={busy} onSettle={(amount) => settle(row, amount)} /><button className="text-button" disabled={busy} onClick={() => cancel(row)}>Cancel hold</button></div> : row.status === 'settled' ? <button className="text-button" disabled={busy} onClick={() => reverse(row)}>Reverse</button> : '—' },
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
  const [beneficiary, setBeneficiary] = useState<JsonRow | null>(null);
  const [preview, setPreview] = useState<JsonRow | null>(null);
  const [receipt, setReceipt] = useState<JsonRow | null>(null);
  const verify = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const form = event.currentTarget;
    const data = new FormData(form);
    setBusy(true); setMessage(''); setLocalError('');
    try {
      const result = await request(`/api/v1/accounts/${account.id}/beneficiaries/verify`, { method: 'POST', body: JSON.stringify({ email: String(data.get('email')), mobile: String(data.get('mobile')), name: String(data.get('recipient_name')), destination_identifier: String(data.get('destination')), bank_name: String(data.get('bank_name')), routing_details: String(data.get('routing')), external_attestation: data.get('external_attestation') === 'on' }) });
      setBeneficiary(result);
      setReceipt(null);
      setMessage('Recipient lookup completed. Review the verification status before continuing.');
    } catch (cause) { const detail = (cause as Error).message; setLocalError(detail); onError(detail); }
    finally { setBusy(false); }
  };
  const preparePayment = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!beneficiary) return;
    const data = new FormData(event.currentTarget);
    setBusy(true); setLocalError(''); setMessage('');
    try {
      const result = await request(`/api/v1/accounts/${account.id}/payments/preview`, { method: 'POST', body: JSON.stringify({ beneficiary_id: beneficiary.id, amount_cents: dollarsToCents(String(data.get('amount'))), purpose: String(data.get('purpose')), invoice_reference: String(data.get('invoice_reference')) }) });
      setPreview(result);
    } catch (cause) { const detail = (cause as Error).message; setLocalError(detail); onError(detail); }
    finally { setBusy(false); }
  };
  const cancelPreview = async () => {
    if (preview?.confirmation_id) {
      try { await request(`/api/v1/accounts/${account.id}/payments/confirmations/${preview.confirmation_id}/cancel`, { method: 'POST', body: '{}' }); }
      catch (cause) { setLocalError((cause as Error).message); }
    }
    setPreview(null);
  };
  const confirmPayment = async () => {
    if (!preview?.confirmation_id || busy) return;
    setBusy(true); setLocalError('');
    try {
      const result = await request(`/api/v1/accounts/${account.id}/payments`, { method: 'POST', body: JSON.stringify({ confirmation_id: preview.confirmation_id }) });
      setReceipt(result); setPreview(null); setMessage('Payment confirmed. Funds are reserved pending the simulated provider event.'); payments.reload();
    } catch (cause) { const detail = (cause as Error).message; setLocalError(detail); onError(detail); }
    finally { setBusy(false); }
  };
  const changeStatus = async (payment: JsonRow, action: 'complete' | 'fail' | 'return') => {
    const label = action === 'complete' ? 'complete this simulated payment' : action === 'fail' ? 'mark this simulated payment failed' : 'record a return for this payment';
    if (!window.confirm(`Confirm you want to ${label}?`)) return;
    setBusy(true); setLocalError(''); setMessage('');
    try {
      await request(`/api/v1/accounts/${account.id}/payments/${payment.id}/${action}`, { method: 'POST', body: JSON.stringify({ provider_event_id: `${action}-${crypto.randomUUID()}` }) });
      setMessage(action === 'complete' ? 'Payment completed.' : action === 'fail' ? 'Payment failed and its reservation was released.' : 'Payment returned with a compensating ledger entry.');
      payments.reload();
    } catch (cause) { const detail = (cause as Error).message; setLocalError(detail); onError(detail); }
    finally { setBusy(false); }
  };
  return <>
    <Notice message={localError || payments.error} error /><Notice message={message} />
    <Panel title="1 · Recipient details" description="A Ledgerly account match requires the registered email and exact Ledgerly account number. Email or phone alone never proves an external bank account.">
      <form className="form-grid recipient-grid" onChange={() => { setBeneficiary(null); setPreview(null); setReceipt(null); }} onSubmit={verify}>
        <label>Recipient name<input name="recipient_name" maxLength={120} required placeholder="Recipient legal or business name" /></label>
        <label>Recipient email (optional)<input name="email" type="email" placeholder="recipient@example.test" /></label>
        <label>Recipient mobile (optional)<input name="mobile" inputMode="tel" placeholder="+1 415 555 0100" /></label>
        <label>Account number / payment ID<input name="destination" maxLength={64} required placeholder="Ledgerly account or external destination" /></label>
        <label>Bank name (external)<input name="bank_name" maxLength={120} placeholder="Bank or destination provider" /></label>
        <label>IFSC / routing detail (optional)<input name="routing" maxLength={64} placeholder="Routing identifier" /></label>
        <label className="attestation-field"><input type="checkbox" name="external_attestation" /> I independently checked external beneficiary details. Ledgerly has not verified account ownership.</label>
        <button className="primary" disabled={busy}>{busy ? 'Checking recipient…' : 'Continue · Verify recipient'}</button>
      </form>
    </Panel>
    {beneficiary && <>
      <Panel title="2 · Recipient lookup result" description={String(beneficiary.notice)}>
        <div className="verified-recipient"><StateBadge value={beneficiary.verification_status} /><div><b>{String(beneficiary.verified_name)}</b><small>{String(beneficiary.business_name || (beneficiary.beneficiary_type === 'external' ? 'External recipient' : 'Ledgerly recipient'))}</small></div><span className="mono">{String(beneficiary.destination_mask)}</span>{Boolean(beneficiary.bank_name) && <small>{String(beneficiary.bank_name)}</small>}</div>
      </Panel>
      <Panel title="3 · Payment details" description="This is a simulated outbound payment. No tax or fee is added unless an applicable configured rule exists.">
        <form className="form-grid" onSubmit={preparePayment}><label>Amount (USD)<input name="amount" inputMode="decimal" required placeholder="125.00" /></label><label>Payment purpose<input name="purpose" maxLength={240} required placeholder="Invoice INV-1042 supplier payment" /></label><label>Invoice / reference (optional)<input name="invoice_reference" maxLength={80} placeholder="INV-1042" /></label><button className="primary" disabled={busy}>{busy ? 'Preparing confirmation…' : 'Review payment'}</button></form>
      </Panel>
    </>}
    {receipt && <Panel title="Payment receipt" description="The payment is pending a simulated provider event; this is not proof of an external bank transfer."><dl className="detail-list"><dt>Payment reference</dt><dd className="mono">{String(receipt.reference)}</dd><dt>Recipient</dt><dd>{String(receipt.recipient_name)}</dd><dt>Amount</dt><dd>{money(Number(receipt.amount_cents), String(receipt.currency || 'USD'))}</dd><dt>Status</dt><dd><StateBadge value={receipt.status} /></dd></dl><button className="secondary compact" onClick={() => downloadPaymentReceipt(receipt)}>Download receipt</button></Panel>}
    {preview && <div className="modal-backdrop" role="presentation"><section className="panel confirmation-modal" role="dialog" aria-modal="true" aria-labelledby="payment-confirmation-title"><p className="eyebrow">4 · Final review</p><h2 id="payment-confirmation-title">Confirm this payment</h2><p className="muted">The server will recheck account authorization, available funds, beneficiary status, and this stored preview before creating the payment.</p><dl className="detail-list"><dt>Verified recipient</dt><dd>{String(preview.recipient_name)}</dd><dt>Business</dt><dd>{String(preview.recipient_business_name || '—')}</dd><dt>Destination</dt><dd>{String(preview.recipient_account_mask)} · {String(preview.bank_name || preview.beneficiary_type || 'Payment destination')}</dd><dt>Verification</dt><dd><StateBadge value={preview.verification_status} /></dd><dt>Purpose</dt><dd>{String(preview.purpose)}</dd><dt>Payment reference</dt><dd className="mono">Preview {String(preview.confirmation_id).slice(0, 8).toUpperCase()}</dd><dt>Amount</dt><dd>{money(Number(preview.amount_cents), String(preview.currency || 'USD'))}</dd><dt>Fees</dt><dd>{money(Number(preview.fee_cents), String(preview.currency || 'USD'))}</dd><dt>Tax</dt><dd>{money(Number(preview.tax_cents), String(preview.currency || 'USD'))}</dd><dt>Total debit</dt><dd><b>{money(Number(preview.total_debit_cents), String(preview.currency || 'USD'))}</b></dd><dt>Expected status</dt><dd><StateBadge value={preview.expected_status} /></dd><dt>Expires</dt><dd>{shortDate(preview.expires_at)}</dd></dl><p className="notice">{String(preview.verification_notice)}</p><div className="confirmation-actions"><button className="secondary" disabled={busy} onClick={cancelPreview}>Cancel</button><button className="primary" disabled={busy} onClick={confirmPayment}>{busy ? 'Submitting…' : 'Confirm Payment'}</button></div></section></div>}
    <Panel title="Payment history" description="Provider status events and ledger postings are recorded for each payment." count={payments.rows.length}><DataTable rows={payments.rows} columns={[
      { key: 'recipient_name', label: 'Recipient', render: (row) => <Link className="detail-trigger" href={`/business/payments/${row.id}`}>{String(row.recipient_name)}</Link> }, { key: 'reference', label: 'Payment reference' },
      { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
      { key: 'amount_cents', label: 'Amount', render: (row) => money(Number(row.amount_cents), String(row.currency || account.currency)) },
      { key: 'created_at', label: 'Created', render: (row) => shortDate(row.created_at) },
      { key: 'actions', label: 'Simulator event', render: (row) => row.status === 'pending' ? <div className="card-event-actions"><button className="text-button" disabled={busy} onClick={() => changeStatus(row, 'complete')}>Complete</button><button className="text-button" disabled={busy} onClick={() => changeStatus(row, 'fail')}>Mark failed</button></div> : row.status === 'completed' ? <button className="text-button" disabled={busy} onClick={() => changeStatus(row, 'return')}>Record return</button> : '—' },
    ]} emptyTitle="No payments yet" emptyDetail="Payments created for this account will appear here." /></Panel>
  </>;
}

function downloadPaymentReceipt(payment: JsonRow) {
  const text = ['Ledgerly simulated payment receipt', `Reference: ${payment.reference}`, `Recipient: ${payment.recipient_name}`, `Amount: ${money(Number(payment.amount_cents), String(payment.currency || 'USD'))}`, `Purpose: ${payment.purpose || '—'}`, `Status: ${payment.status}`, 'This receipt does not prove an external transfer.'].join('\n');
  const blob = new Blob([text], { type: 'text/plain;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement('a'); anchor.href = url; anchor.download = `ledgerly-payment-${String(payment.reference || payment.id)}.txt`; anchor.click(); URL.revokeObjectURL(url);
}

function PaymentDetails({ account, path, request }: { account: Account; path: string; request: APIRequest }) {
  const id = path.split('/').filter(Boolean).at(-1);
  const resource = useApiObject<JsonRow>(request, id ? `/api/v1/accounts/${account.id}/payments/${encodeURIComponent(id)}` : '');
  const payment = resource.data;
  return <><Link className="back-link" href="/business/payments">← Back to payments</Link><Panel title={payment ? String(payment.recipient_name) : 'Payment details'} description="Outbound payment status and linked references">
    <Notice message={resource.error} error />
    {resource.loading ? <p className="muted">Loading payment…</p> : payment ? <><dl className="detail-list"><dt>Transaction ID</dt><dd className="mono">{String(payment.id)}</dd><dt>Recipient</dt><dd>{String(payment.recipient_name)}</dd><dt>Account ending</dt><dd>{String(payment.recipient_account_mask)}</dd><dt>Amount</dt><dd>{money(Number(payment.amount_cents), String(payment.currency || account.currency))}</dd><dt>Fees</dt><dd>{money(Number(payment.fee_cents || 0), String(payment.currency || account.currency))}</dd><dt>Total debit</dt><dd>{money(Number(payment.amount_cents) + Number(payment.fee_cents || 0), String(payment.currency || account.currency))}</dd><dt>Purpose</dt><dd>{String(payment.purpose || '—')}</dd><dt>Invoice reference</dt><dd>{String(payment.invoice_reference || '—')}</dd><dt>Status</dt><dd><StateBadge value={payment.status} /></dd><dt>Reference</dt><dd className="mono">{String(payment.reference)}</dd><dt>Provider</dt><dd>Internal simulator</dd><dt>Created</dt><dd>{shortDate(payment.created_at)}</dd><dt>Completed</dt><dd>{shortDate(payment.completed_at)}</dd><dt>Failure / return details</dt><dd>{String(payment.failure_reason || '—')}</dd><dt>Reserved funds</dt><dd>{money(Number(payment.active_hold_cents || 0), String(payment.currency || account.currency))}</dd></dl><button className="secondary compact" onClick={() => downloadPaymentReceipt(payment)}>Download receipt</button></> : <EmptyState title="Payment not found" detail="This payment may not belong to your account." />}
  </Panel>
  {id && <FlowSection request={request} path={`/api/v1/accounts/${account.id}/payments/${encodeURIComponent(id)}/flow`} title="Payment flow" description="This payment's route through the ledger, including any settlement or return." />}
  </>;
}

function ReceivedPayments({ account, request }: { account: Account; request: APIRequest }) {
  const received = useApiRows(request, `/api/v1/accounts/${account.id}/payments/received`, 'payments');
  return <Panel title="Received payments" description="Completed payments into this account. As the receiver you decide how each remainder is settled." count={received.rows.length}>
    <Notice message={received.error} error />
    <DataTable rows={received.rows} columns={[
      { key: 'sender_name', label: 'Sender', render: (row) => <b>{String(row.sender_name || 'Unknown sender')}{row.sender_business ? <small>{String(row.sender_business)}</small> : null}</b> },
      { key: 'reference', label: 'Reference', render: (row) => <Link className="detail-trigger" href={`/business/received/${row.id}`}>{String(row.reference)}</Link> },
      { key: 'original_received_cents', label: 'Received', render: (row) => money(Number(row.original_received_cents), String(row.currency || account.currency)) },
      { key: 'settled_cents', label: 'Settled', render: (row) => money(Number(row.settled_cents), String(row.currency || account.currency)) },
      { key: 'returned_cents', label: 'Returned', render: (row) => money(Number(row.returned_cents), String(row.currency || account.currency)) },
      { key: 'remaining_eligible_cents', label: 'Remaining', render: (row) => <b>{money(Number(row.remaining_eligible_cents), String(row.currency || account.currency))}</b> },
      { key: 'payment_status', label: 'Payment', render: (row) => <StateBadge value={row.payment_status} /> },
      { key: 'settlement_status', label: 'Settlement', render: (row) => <StateBadge value={row.settlement_status} /> },
      { key: 'completed_at', label: 'Completed', render: (row) => shortDate(row.completed_at) },
      { key: 'actions', label: '', render: (row) => <Link className="detail-trigger" href={`/business/received/${row.id}`}>Review &amp; settle</Link> },
    ]} emptyTitle="No received payments yet" emptyDetail="Completed incoming payments will appear here with their settlement options." />
  </Panel>;
}

function ReceivedDetail({ account, path, request, onError }: { account: Account; path: string; request: APIRequest; onError: (value: string) => void }) {
  const id = path.split('/').filter(Boolean).at(-1) || '';
  const detail = useApiObject<JsonRow>(request, id ? `/api/v1/accounts/${account.id}/payments/${encodeURIComponent(id)}/settlement` : '');
  const [preview, setPreview] = useState<JsonRow | null>(null);
  const [pendingBody, setPendingBody] = useState<Record<string, number> | null>(null);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const [localError, setLocalError] = useState('');
  const data = detail.data;
  const payment = (data?.payment || null) as JsonRow | null;
  const settlements = Array.isArray(data?.settlements) ? data?.settlements as JsonRow[] : [];
  const returns = Array.isArray(data?.returns) ? data?.returns as JsonRow[] : [];
  const currency = String(payment?.currency || account.currency);
  const remaining = Number(data?.remaining_eligible_cents ?? 0);
  const startPreview = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const values = new FormData(event.currentTarget);
    setBusy(true); setLocalError(''); setMessage('');
    try {
      const body: Record<string, number> = { settlement_amount_cents: dollarsToCents(String(values.get('settlement_amount'))) };
      const returnRaw = String(values.get('return_amount') || '').trim();
      if (returnRaw) body.return_amount_cents = dollarsToCents(returnRaw);
      const result = await request(`/api/v1/accounts/${account.id}/payments/${encodeURIComponent(id)}/settlements/preview`, { method: 'POST', body: JSON.stringify(body) });
      setPendingBody(body);
      setPreview(result);
    } catch (cause) { const detail = (cause as Error).message; setLocalError(detail); onError(detail); }
    finally { setBusy(false); }
  };
  const confirmSettlement = async () => {
    if (!pendingBody || busy) return;
    setBusy(true); setLocalError('');
    try {
      await request(`/api/v1/accounts/${account.id}/payments/${encodeURIComponent(id)}/settlements`, {
        method: 'POST',
        headers: { 'Idempotency-Key': `settle-${crypto.randomUUID()}` },
        body: JSON.stringify(pendingBody),
      });
      setPreview(null); setPendingBody(null);
      setMessage('Settlement recorded. The remainder was returned to the sender with a compensating journal entry.');
      detail.reload();
    } catch (cause) { const detailError = (cause as Error).message; setLocalError(detailError); onError(detailError); }
    finally { setBusy(false); }
  };
  return <>
    <Link className="back-link" href="/business/received">← Back to received payments</Link>
    <Notice message={detail.error || localError} error /><Notice message={message} />
    {detail.loading && !data ? <p className="muted">Loading received payment…</p> : !data || !payment ? <EmptyState title="Received payment not found" detail="This payment may not belong to your account." /> : <>
      <div className="settlement-breakdown">
        <article><span>Original received</span><strong>{money(Number(data.original_received_cents), currency)}</strong><small>{String(payment.reference)}</small></article>
        <article><span>Settled so far</span><strong>{money(Number(data.total_settled_cents), currency)}</strong><small>{settlements.length} settlement{settlements.length === 1 ? '' : 's'} recorded</small></article>
        <article><span>Returned to sender</span><strong>{money(Number(data.total_returned_cents), currency)}</strong><small>{returns.length} compensating return{returns.length === 1 ? '' : 's'}</small></article>
        <article><span>Remaining eligible</span><strong>{money(remaining, currency)}</strong><small>{money(Number(data.unsettled_balance_cents), currency)} unsettled balance</small></article>
      </div>
      <Panel title="Receiver settlement decision" description="Settlement never re-debits your account: funds you already hold are allocated, and the unsettled remainder is returned to the sender.">
        {remaining > 0 ? <form className="settlement-form" onSubmit={startPreview}>
          <label>Settlement amount (USD)<input name="settlement_amount" inputMode="decimal" required placeholder="80.00" /></label>
          <label>Return to sender now (optional, USD)<input name="return_amount" inputMode="decimal" placeholder="Leave blank to return the full remainder" /></label>
          <button className="primary" disabled={busy}>{busy ? 'Checking…' : 'Preview settlement'}</button>
          <p className="muted" style={{ gridColumn: '1 / -1' }}>{String(data.tax_applicable ? `Tax applies: ${String(data.tax_reason)}` : `No configured tax rule applies — ${String(data.tax_reason || 'recorded as zero')}`)} · {String(data.fee_reason || 'No fees apply')}</p>
        </form> : <p className="notice">This payment is fully settled or returned — no eligible remainder remains.</p>}
        <div className="table-wrap"><table><thead><tr><th>Settlement reference</th><th>Settled</th><th>Returned</th><th>Tax</th><th>Fee</th><th>Status</th><th>Recorded</th></tr></thead><tbody>
          {settlements.map((row) => <tr key={String(row.id)}><td className="mono">{String(row.settlement_reference)}</td><td>{money(Number(row.settlement_amount_cents), String(row.currency || currency))}</td><td>{money(Number(row.returned_amount_cents), String(row.currency || currency))}</td><td>{money(Number(row.tax_cents), String(row.currency || currency))}</td><td>{money(Number(row.fee_cents), String(row.currency || currency))}</td><td><StateBadge value={row.status} /></td><td>{shortDate(row.created_at)}</td></tr>)}
          {!settlements.length && <tr><td colSpan={7}><span className="muted">No settlements recorded yet.</span></td></tr>}
        </tbody></table></div>
        <div className="table-wrap" style={{ marginTop: 14 }}><table><thead><tr><th>Return reference</th><th>Amount</th><th>Journal</th><th>Recorded</th></tr></thead><tbody>
          {returns.map((row) => <tr key={String(row.id)}><td className="mono">{String(row.reference)}</td><td>{money(Number(row.amount_cents), String(row.currency || currency))}</td><td className="mono">{String(row.journal_transaction_id)}</td><td>{shortDate(row.created_at)}</td></tr>)}
          {!returns.length && <tr><td colSpan={4}><span className="muted">No returns recorded yet.</span></td></tr>}
        </tbody></table></div>
      </Panel>
      <FlowSection request={request} path={`/api/v1/accounts/${account.id}/payments/${encodeURIComponent(id)}/flow`} title="Payment flow" description="How this payment connected to your account, its settlement allocations and any returns." />
      {preview && <div className="modal-backdrop" role="presentation"><section className="panel confirmation-modal" role="dialog" aria-modal="true" aria-labelledby="settlement-preview-title">
        <p className="eyebrow">Receiver · Settlement preview</p><h2 id="settlement-preview-title">Confirm this settlement</h2>
        <p className="muted">Your account is not debited again. The settlement allocates funds you already hold; any return posts a compensating journal to the sender.</p>
        <dl className="detail-list">
          <dt>Payment reference</dt><dd className="mono">{String(preview.payment_reference)}</dd>
          <dt>Sender</dt><dd>{String(preview.sender_name)}{preview.sender_business ? ` · ${String(preview.sender_business)}` : ''}</dd>
          <dt>Eligible remaining</dt><dd>{money(Number(preview.eligible_remaining_cents), String(preview.currency))}</dd>
          <dt>Settlement now</dt><dd><b>{money(Number(preview.settlement_amount_cents), String(preview.currency))}</b></dd>
          <dt>Return to sender</dt><dd>{money(Number(preview.return_amount_cents), String(preview.currency))}</dd>
          <dt>Total accounted</dt><dd>{money(Number(preview.total_accounted_cents), String(preview.currency))}</dd>
          <dt>Remaining after</dt><dd>{money(Number(preview.remaining_after_cents), String(preview.currency))}</dd>
          <dt>Fees</dt><dd>{money(Number(preview.fee_total_cents), String(preview.currency))} · {String(preview.fee_reason || 'no fee applies')}</dd>
          <dt>Tax</dt><dd>{money(Number(preview.tax_total_cents), String(preview.currency))} · {String(preview.tax_reason || 'no tax applies')}</dd>
          <dt>Net settlement</dt><dd><b>{money(Number(preview.net_settlement_amount_cents), String(preview.currency))}</b></dd>
          <dt>Settlement model</dt><dd>{String(preview.settlement_model)}</dd>
        </dl>
        <p className="notice">{String(preview.note)}</p>
        <div className="confirmation-actions"><button className="secondary" disabled={busy} onClick={() => { setPreview(null); setPendingBody(null); }}>Cancel</button><button className="primary" disabled={busy} onClick={confirmSettlement}>{busy ? 'Recording…' : 'Confirm settlement'}</button></div>
      </section></div>}
    </>}
  </>;
}

function AccountFlow({ account, request }: { account: Account; request: APIRequest }) {
  return <FlowSection request={request} path={`/api/v1/accounts/${account.id}/financial-flow`} title="Account financial flow" description="How funds arrived, settled, returned and left this account. Read-only visualization of persisted records." />;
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
  if (path.startsWith('/business/received/')) return { key: 'received-detail', title: 'Received payment', description: 'Review settlement history and decide how the remainder is settled.' };
  if (path === '/business/received') return { key: 'received', title: 'Received payments', description: 'Incoming completed payments and your settlement decisions.' };
  if (path === '/business/flow') return { key: 'flow', title: 'Financial flow', description: 'Read-only visualization of how money moved through your account.' };
  if (path === '/business/statement') return { key: 'statement', title: 'Account statement', description: 'Review and download posted account activity.' };
  if (path === '/business/connections') return { key: 'connections', title: 'Sandbox connections', description: 'Configure test funding and import external bank activity.' };
  return { key: 'overview', title: 'Business overview', description: 'Your available funds and recent account activity.' };
}
