'use client';

import { useMemo, useState } from 'react';
import Link from 'next/link';
import { FlowSection } from './financial-flow';
import { APIRequest, DataTable, EmptyState, JsonRow, money, Notice, PageHeading, Panel, shortDate, StateBadge, StatCards, useApiObject, useApiRows, WorkspaceFrame } from './components';

export default function OperationsPages({ path, request, onLogout }: { path: string; request: APIRequest; onLogout: () => void }) {
  const screen = operationsScreen(path);
  return <WorkspaceFrame role="ops" title="Operations review" onLogout={onLogout}>
    <PageHeading eyebrow="Operations" title={screen.title} description={screen.description} />
    <OperationsScreen screen={screen.key} path={path} request={request} />
  </WorkspaceFrame>;
}

function OperationsScreen({ screen, path, request }: { screen: string; path: string; request: APIRequest }) {
  if (screen === 'users') return <UsersExplorer request={request} />;
  if (screen === 'user-detail') return <UserDetail path={path} request={request} />;
  if (screen === 'businesses') return <Businesses path={path} request={request} />;
  if (screen === 'accounts') return <Accounts path={path} request={request} />;
  if (screen === 'transactions') return <Transactions path={path} request={request} />;
  if (screen === 'cards') return <Cards path={path} request={request} />;
  if (screen === 'payments') return <Payments path={path} request={request} />;
  if (screen === 'reconciliation') return <Reconciliation request={request} />;
  if (screen === 'investigations') return <Investigations path={path} request={request} />;
  if (screen === 'webhooks') return <Webhooks path={path} request={request} />;
  if (screen === 'external') return <ExternalTransactions path={path} request={request} />;
  if (screen === 'audit') return <Audit request={request} />;
  return <Overview request={request} />;
}

function UsersExplorer({ request }: { request: APIRequest }) {
  const [query, setQuery] = useState('');
  const [submitted, setSubmitted] = useState('');
  const resource = useApiRows(request, `/api/v1/ops/users?q=${encodeURIComponent(submitted)}`, 'users');
  return <Panel title="User financial explorer" description="Search by email, name, business, account number, payment reference or journal reference. Account numbers are masked." count={resource.rows.length}>
    <Notice message={resource.error} error />
    <form className="ops-toolbar" onSubmit={(event) => { event.preventDefault(); setSubmitted(query.trim()); }}>
      <input aria-label="Search users" value={query} onChange={(event) => setQuery(event.target.value)} placeholder="Search users, accounts, payments, journals…" />
      <button className="secondary compact" type="submit">Search</button>
      {submitted && <button className="text-button" type="button" onClick={() => { setQuery(''); setSubmitted(''); }}>Clear</button>}
    </form>
    <DataTable rows={resource.rows} columns={[
      { key: 'email', label: 'User', render: (row) => <Link className="detail-trigger" href={`/operations/users/${row.user_id}`}>{String(row.email)}</Link> },
      { key: 'full_name', label: 'Name' }, { key: 'role', label: 'Role', render: (row) => <StateBadge value={row.role} /> },
      { key: 'business_name', label: 'Business' },
      { key: 'account_number', label: 'Account', render: (row) => <span className="mono">{String(row.account_number || '—')}</span> },
      { key: 'created_at', label: 'Created', render: (row) => shortDate(row.created_at) },
      { key: 'actions', label: '', render: (row) => <Link className="detail-trigger" href={`/operations/users/${row.user_id}`}>Open explorer</Link> },
    ]} emptyTitle="No users found" emptyDetail="Adjust the search query, or clear it to list every user." />
  </Panel>;
}

function UserDetail({ path, request }: { path: string; request: APIRequest }) {
  const id = path.split('/').filter(Boolean).at(-1) || '';
  const detail = useApiObject<JsonRow>(request, id ? `/api/v1/ops/users/${encodeURIComponent(id)}` : '');
  const accounts = useApiRows(request, id ? `/api/v1/ops/users/${encodeURIComponent(id)}/accounts` : '', 'accounts');
  const history = useApiRows(request, id ? `/api/v1/ops/users/${encodeURIComponent(id)}/transactions` : '', 'transactions');
  const user = (detail.data?.user || null) as JsonRow | null;
  const businesses = Array.isArray(detail.data?.businesses) ? detail.data?.businesses as JsonRow[] : [];
  const totals = (detail.data?.totals || null) as Record<string, number> | null;
  return <>
    <Link className="back-link" href="/operations/users">← Back to user search</Link>
    <Notice message={detail.error || accounts.error || history.error} error />
    {detail.loading && !user ? <p className="muted">Loading user…</p> : !user ? <EmptyState title="User not found" detail="No user matches this ID." /> : <>
      <Panel title={String(user.full_name)} description="Identity, businesses and lifetime totals derived from persisted records.">
        <dl className="detail-list"><dt>User ID</dt><dd className="mono">{String(user.user_id)}</dd><dt>Email</dt><dd>{String(user.email)}</dd><dt>Role</dt><dd><StateBadge value={user.role} /></dd><dt>Created</dt><dd>{shortDate(user.created_at)}</dd></dl>
        <div className="table-wrap" style={{ marginTop: 12 }}><table><thead><tr><th>Business</th><th>Legal name</th><th>Status</th></tr></thead><tbody>
          {businesses.map((row) => <tr key={String(row.business_id)}><td><b>{String(row.display_name)}</b></td><td>{String(row.legal_name)}</td><td><StateBadge value={row.status} /></td></tr>)}
          {!businesses.length && <tr><td colSpan={3}><span className="muted">No businesses linked.</span></td></tr>}
        </tbody></table></div>
      </Panel>
      {totals && <StatCards items={[
        { label: 'Incoming', value: money(Number(totals.total_incoming_cents), 'USD'), note: 'Completed payments received', primary: true },
        { label: 'Outgoing', value: money(Number(totals.total_outgoing_cents), 'USD'), note: 'Completed payments sent' },
        { label: 'Settled', value: money(Number(totals.total_settled_cents), 'USD'), note: 'Receiver settlements' },
        { label: 'Returned to senders', value: money(Number(totals.total_returned_to_senders_cents), 'USD'), note: 'Compensating returns' },
        { label: 'Tax recorded', value: money(Number(totals.total_tax_cents), 'USD'), note: 'Tax components' },
        { label: 'Fees recorded', value: money(Number(totals.total_fee_cents), 'USD'), note: 'Fee components' },
      ]} />}
      <Panel title="Accounts" description="Masked account numbers with backend-calculated balances." count={accounts.rows.length}>
        <DataTable rows={accounts.rows} columns={[
          { key: 'business_name', label: 'Business' },
          { key: 'account_number', label: 'Account', render: (row) => <span className="mono">{String(row.account_number)}</span> },
          { key: 'ledger_balance_cents', label: 'Ledger', render: (row) => money(Number(row.ledger_balance_cents), String(row.currency || 'USD')) },
          { key: 'active_holds_cents', label: 'Holds', render: (row) => money(Number(row.active_holds_cents), String(row.currency || 'USD')) },
          { key: 'available_balance_cents', label: 'Available', render: (row) => <b>{money(Number(row.available_balance_cents), String(row.currency || 'USD'))}</b> },
          { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
        ]} emptyTitle="No accounts" emptyDetail="Accounts owned by this user will appear here." />
      </Panel>
      <Panel title="Unified transaction history" description="Journal, payment, settlement, return and card records in one timeline." count={history.rows.length}>
        <SearchTable rows={history.rows} columns={[
          { key: 'created_at', label: 'When', render: (row) => shortDate(row.created_at) },
          { key: 'record_type', label: 'Record', render: (row) => <StateBadge value={row.record_type} /> },
          { key: 'reference', label: 'Reference', render: (row) => <span className="mono">{String(row.reference || '—')}</span> },
          { key: 'description', label: 'Description' },
          { key: 'direction', label: 'Direction', render: (row) => row.direction ? String(row.direction) : '—' },
          { key: 'amount_cents', label: 'Amount', render: (row) => row.amount_cents ? money(Number(row.amount_cents), String(row.currency || 'USD')) : '—' },
          { key: 'status', label: 'Status', render: (row) => row.status ? <StateBadge value={row.status} /> : '—' },
        ]} emptyTitle="No records" emptyDetail="Financial records linked to this user's accounts will appear here." />
      </Panel>
      <FlowSection request={request} path={`/api/v1/ops/users/${encodeURIComponent(id)}/financial-flow`} title="User financial flow" description="Read-only visualization of this user's accounts, payments, settlements and returns." />
    </>}
  </>;
}

function Overview({ request }: { request: APIRequest }) {
  const summary = useApiObject<{ businesses: number; accounts: number; open_cases: number; webhook_failures: number }>(request, '/api/v1/ops/overview');
  const cases = useApiRows(request, '/api/v1/ops/reconciliation/cases', 'cases');
  const accounts = useApiRows(request, '/api/v1/ops/accounts', 'accounts');
  const s = summary.data;
  return <>
    <Notice message={summary.error || cases.error || accounts.error} error />
    <StatCards items={[
      { label: 'Businesses', value: String(s?.businesses ?? '—'), note: 'Registered workspace customers', primary: true },
      { label: 'Accounts', value: String(s?.accounts ?? '—'), note: 'Ledger-backed accounts' },
      { label: 'Open cases', value: String(s?.open_cases ?? '—'), note: 'Require reviewer attention' },
      { label: 'Webhook failures', value: String(s?.webhook_failures ?? '—'), note: 'Provider events needing review' },
    ]} />
    <div className="dashboard-grid owner-overview-grid">
      <Panel title="Accounts requiring attention" description="Backend-derived balances and active holds" count={accounts.rows.length}>
        <DataTable rows={accounts.rows.filter((row) => Number(row.active_holds_cents) > 0).slice(0, 6)} columns={[
          { key: 'business_name', label: 'Business' }, { key: 'account_number', label: 'Account' },
          { key: 'available_balance_cents', label: 'Available', render: (row) => money(Number(row.available_balance_cents), String(row.currency || 'USD')) },
          { key: 'active_holds_cents', label: 'Holds', render: (row) => money(Number(row.active_holds_cents), String(row.currency || 'USD')) },
        ]} emptyTitle="No active holds" emptyDetail="Accounts with reserved funds will appear here." />
      </Panel>
      <Panel title="Open investigations" description="Resolve with notes to preserve an audit trail" count={cases.rows.filter((row) => row.status !== 'resolved').length}>
        {cases.rows.filter((row) => row.status !== 'resolved').slice(0, 5).map((row) => <div className="business-row" key={String(row.id)}><StateBadge value={row.discrepancy_type} /><div><b>{String(row.business_name || 'Account review')}</b><small>{String(row.summary)}</small></div></div>)}
        {!cases.rows.some((row) => row.status !== 'resolved') && <EmptyState title="No open investigations" detail="Discrepancies created by reconciliation will appear here." />}
      </Panel>
    </div>
  </>;
}

function Businesses({ path, request }: { path: string; request: APIRequest }) {
  const resource = useApiRows(request, '/api/v1/ops/businesses', 'businesses');
  const id = path.split('/').filter(Boolean).at(-1);
  const rows = id && id !== 'businesses' ? resource.rows.filter((row) => String(row.id) === id) : resource.rows;
  return <Panel title={id && id !== 'businesses' ? 'Business details' : 'All businesses'} description="Fictional businesses registered in the Ledgerly workspace." count={rows.length}>
    <Notice message={resource.error} error />
    <SearchTable rows={rows} columns={[
      { key: 'display_name', label: 'Business', render: (row) => <Link className="detail-trigger" href={`/operations/businesses/${row.id}`}>{String(row.display_name)}</Link> },
      { key: 'legal_name', label: 'Legal name' }, { key: 'accounts', label: 'Accounts' },
      { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
      { key: 'created_at', label: 'Created', render: (row) => shortDate(row.created_at) },
    ]} emptyTitle="No businesses found" emptyDetail="Registered businesses will appear here." />
  </Panel>;
}

function Accounts({ path, request }: { path: string; request: APIRequest }) {
  const resource = useApiRows(request, '/api/v1/ops/accounts', 'accounts');
  const id = path.split('/').filter(Boolean).at(-1);
  const rows = id && id !== 'accounts' ? resource.rows.filter((row) => String(row.id) === id) : resource.rows;
  return <Panel title={id && id !== 'accounts' ? 'Account details' : 'All business accounts'} description="Balances are calculated by the backend from posted journals and active holds." count={rows.length}>
    <Notice message={resource.error} error />
    <SearchTable rows={rows} columns={[
      { key: 'business_name', label: 'Business' }, { key: 'account_number', label: 'Account', render: (row) => <Link className="detail-trigger" href={`/operations/accounts/${row.id}`}>{String(row.account_number)}</Link> },
      { key: 'ledger_balance_cents', label: 'Ledger balance', render: (row) => money(Number(row.ledger_balance_cents), String(row.currency || 'USD')) },
      { key: 'active_holds_cents', label: 'Pending holds', render: (row) => money(Number(row.active_holds_cents), String(row.currency || 'USD')) },
      { key: 'available_balance_cents', label: 'Available', render: (row) => money(Number(row.available_balance_cents), String(row.currency || 'USD')) },
      { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
    ]} emptyTitle="No accounts found" emptyDetail="Business accounts will appear here." />
  </Panel>;
}

function Transactions({ path, request }: { path: string; request: APIRequest }) {
  const resource = useApiRows(request, '/api/v1/ops/transactions', 'transactions');
  const id = path.split('/').filter(Boolean).at(-1);
  if (id && id !== 'transactions') return <OpsTransactionDetail id={id} request={request} />;
  return <Panel title="All posted transactions" description="Each journal is balanced and linked to a reference and account." count={resource.rows.length}>
    <Notice message={resource.error} error />
    <SearchTable rows={resource.rows} columns={[
      { key: 'created_at', label: 'Posted', render: (row) => shortDate(row.created_at) },
      { key: 'description', label: 'Description', render: (row) => <Link className="detail-trigger" href={`/operations/transactions/${row.id}`}>{String(row.description)}</Link> }, { key: 'reference', label: 'Reference' },
      { key: 'transaction_type', label: 'Type', render: (row) => String(row.transaction_type).replaceAll('_', ' ') },
      { key: 'account_count', label: 'Accounts' },
      { key: 'debit_cents', label: 'Debits', render: (row) => money(Number(row.debit_cents), String(row.currency || 'USD')) },
      { key: 'credit_cents', label: 'Credits', render: (row) => money(Number(row.credit_cents), String(row.currency || 'USD')) },
      { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
    ]} emptyTitle="No posted journals" emptyDetail="Financial postings from all businesses will appear here." />
  </Panel>;
}

function OpsTransactionDetail({ id, request }: { id: string; request: APIRequest }) {
  const detail = useApiObject<JsonRow>(request, `/api/v1/ops/transactions/${encodeURIComponent(id)}`);
  const tx = (detail.data?.transaction || null) as JsonRow | null;
  const entries = Array.isArray(detail.data?.entries) ? detail.data?.entries as JsonRow[] : [];
  const related = (detail.data?.related || null) as JsonRow | null;
  const history = Array.isArray(detail.data?.history) ? detail.data?.history as JsonRow[] : [];
  const relationships = Array.isArray(detail.data?.relationships) ? detail.data?.relationships as JsonRow[] : [];
  return <>
    <Link className="back-link" href="/operations/transactions">← Back to transactions</Link>
    <Notice message={detail.error} error />
    {detail.loading && !tx ? <p className="muted">Loading transaction…</p> : !tx ? <EmptyState title="Transaction not found" detail="No journal matches this ID." /> : <>
      <Panel title={String(tx.description)} description="Balanced journal with entries, linked records and persisted relationships.">
        <dl className="detail-list"><dt>Reference</dt><dd className="mono">{String(tx.reference)}</dd><dt>Type</dt><dd>{String(tx.transaction_type).replaceAll('_', ' ')}</dd><dt>Status</dt><dd><StateBadge value={tx.status} /></dd><dt>Debits</dt><dd>{money(Number(tx.debit_cents), 'USD')}</dd><dt>Credits</dt><dd>{money(Number(tx.credit_cents), 'USD')}</dd><dt>Posted</dt><dd>{shortDate(tx.posted_at || tx.created_at)}</dd></dl>
        <div className="table-wrap" style={{ marginTop: 12 }}><table><thead><tr><th>Ledger account</th><th>Type</th><th>Account</th><th>Direction</th><th className="right">Amount</th></tr></thead><tbody>
          {entries.map((row) => <tr key={String(row.entry_id)}><td><b>{String(row.ledger_account_name)}</b><small className="mono">{String(row.ledger_account_code)}</small></td><td>{String(row.account_type)}</td><td className="mono">{String(row.account_number || '—')}</td><td>{String(row.direction)}</td><td className="right"><span className={`amount ${row.direction === 'debit' ? 'debit' : 'credit'}`}>{money(Number(row.amount_cents), String(row.currency || 'USD'))}</span></td></tr>)}
        </tbody></table></div>
        {related && <div className="detail-list" style={{ marginTop: 14 }}>
          {related.payment ? <><dt>Related payment</dt><dd className="mono">{String((related.payment as JsonRow).reference)} · <StateBadge value={(related.payment as JsonRow).status} /></dd></> : null}
          {related.return ? <><dt>Related return</dt><dd className="mono">{String((related.return as JsonRow).reference)} · {money(Number((related.return as JsonRow).amount_cents), String((related.return as JsonRow).currency || 'USD'))}</dd></> : null}
          {related.settlement ? <><dt>Related settlement</dt><dd className="mono">{String((related.settlement as JsonRow).settlement_reference)} · {money(Number((related.settlement as JsonRow).settlement_amount_cents), String((related.settlement as JsonRow).currency || 'USD'))}</dd></> : null}
        </div>}
        {history.length > 0 && <div className="table-wrap" style={{ marginTop: 14 }}><table><thead><tr><th>Payment event</th><th>Event ID</th><th>Recorded</th></tr></thead><tbody>
          {history.map((row) => <tr key={String(row.event_id)}><td><StateBadge value={row.event_type} /></td><td className="mono">{String(row.event_id)}</td><td>{shortDate(row.created_at)}</td></tr>)}
        </tbody></table></div>}
        {relationships.length > 0 && <div className="table-wrap" style={{ marginTop: 14 }}><table><thead><tr><th>Relationship</th><th>Source</th><th>Target</th><th>Recorded</th></tr></thead><tbody>
          {relationships.map((row, index) => <tr key={`${String(row.source_id)}-${String(row.target_id)}-${index}`}><td>{String(row.relationship).replaceAll('_', ' ')}</td><td className="mono">{String(row.source_type)} {String(row.source_id).slice(0, 8)}</td><td className="mono">{String(row.target_type)} {String(row.target_id).slice(0, 8)}</td><td>{shortDate(row.created_at)}</td></tr>)}
        </tbody></table></div>}
      </Panel>
      <FlowSection request={request} path={`/api/v1/ops/transactions/${encodeURIComponent(id)}/flow`} title="Transaction flow" description="This journal in context — related payments, settlements and returns." />
    </>}
  </>;
}

function Cards({ path, request }: { path: string; request: APIRequest }) {
  const resource = useApiRows(request, '/api/v1/ops/cards', 'card_transactions');
  const id = path.split('/').filter(Boolean).at(-1);
  const rows = id && id !== 'cards' ? resource.rows.filter((row) => String(row.id) === id) : resource.rows;
  return <Panel title="Card event timeline" description="Authorization, settlement and compensating reversal records." count={resource.rows.length}>
    <Notice message={resource.error} error />
    <SearchTable rows={rows} columns={[
      { key: 'created_at', label: 'Event date', render: (row) => shortDate(row.created_at) }, { key: 'business_name', label: 'Business' },
      { key: 'merchant', label: 'Merchant', render: (row) => <Link className="detail-trigger" href={`/operations/cards/${row.id}`}>{String(row.merchant || 'Card event')}</Link> }, { key: 'card_last4', label: 'Card' },
      { key: 'authorized_amount_cents', label: 'Authorized', render: (row) => money(Number(row.authorized_amount_cents), String(row.currency || 'USD')) },
      { key: 'settled_amount_cents', label: 'Settled', render: (row) => money(Number(row.settled_amount_cents), String(row.currency || 'USD')) },
      { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
    ]} emptyTitle="No card events" emptyDetail="Card authorizations and settlements will appear here." />
  </Panel>;
}

function Payments({ path, request }: { path: string; request: APIRequest }) {
  const resource = useApiRows(request, '/api/v1/ops/payments', 'payments');
  const settlements = useApiRows(request, '/api/v1/ops/settlements', 'settlements');
  const receiverSettlements = useApiRows(request, '/api/v1/ops/settlements', 'receiver_settlements');
  const id = path.split('/').filter(Boolean).at(-1);
  if (id && id !== 'payments') return <OpsPaymentDetail id={id} request={request} />;
  return <><Panel title="Payment monitoring" description="Internal simulator status and associated journal references." count={resource.rows.length}>
    <Notice message={resource.error} error />
    <SearchTable rows={resource.rows} columns={[
      { key: 'created_at', label: 'Created', render: (row) => shortDate(row.created_at) }, { key: 'business_name', label: 'Business' },
      { key: 'recipient_name', label: 'Recipient', render: (row) => <Link className="detail-trigger" href={`/operations/payments/${row.id}`}>{String(row.recipient_name)}</Link> }, { key: 'reference', label: 'Payment reference' },
      { key: 'amount_cents', label: 'Amount', render: (row) => money(Number(row.amount_cents), String(row.currency || 'USD')) },
      { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
      { key: 'journal_transaction_id', label: 'Journal ID', render: (row) => <span className="mono">{String(row.journal_transaction_id || '—')}</span> },
    ]} emptyTitle="No payments" emptyDetail="Outgoing payments will appear here." />
  </Panel><SettlementQueue resource={settlements} /><ReceiverSettlements resource={receiverSettlements} /></>;
}

function ReceiverSettlements({ resource }: { resource: ReturnType<typeof useApiRows> }) {
  return <Panel title="Receiver settlements" description="Allocations receivers made against received payments (retained-allocation model). Read-only." count={resource.rows.length}>
    <Notice message={resource.error} error />
    <DataTable rows={resource.rows} columns={[
      { key: 'created_at', label: 'Recorded', render: (row) => shortDate(row.created_at) },
      { key: 'payment_reference', label: 'Payment', render: (row) => <Link className="detail-trigger" href={`/operations/payments/${row.payment_id}`}>{String(row.payment_reference)}</Link> },
      { key: 'recipient_name', label: 'Recipient' },
      { key: 'settlement_amount_cents', label: 'Settled', render: (row) => money(Number(row.settlement_amount_cents), String(row.currency || 'USD')) },
      { key: 'returned_amount_cents', label: 'Returned', render: (row) => money(Number(row.returned_amount_cents), String(row.currency || 'USD')) },
      { key: 'tax_cents', label: 'Tax', render: (row) => money(Number(row.tax_cents), String(row.currency || 'USD')) },
      { key: 'fee_cents', label: 'Fee', render: (row) => money(Number(row.fee_cents), String(row.currency || 'USD')) },
      { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
      { key: 'settlement_reference', label: 'Settlement reference', render: (row) => <span className="mono">{String(row.settlement_reference)}</span> },
      { key: 'account_number', label: 'Receiver account', render: (row) => <span className="mono">{String(row.account_number)}</span> },
    ]} emptyTitle="No receiver settlements" emptyDetail="Receiver settlement allocations will appear here." />
  </Panel>;
}

function OpsPaymentDetail({ id, request }: { id: string; request: APIRequest }) {
  const detail = useApiObject<JsonRow>(request, `/api/v1/ops/payments/${encodeURIComponent(id)}`);
  const payment = (detail.data?.payment || null) as JsonRow | null;
  const settlements = Array.isArray(detail.data?.settlements) ? detail.data?.settlements as JsonRow[] : [];
  const returns = Array.isArray(detail.data?.returns) ? detail.data?.returns as JsonRow[] : [];
  const relationships = Array.isArray(detail.data?.relationships) ? detail.data?.relationships as JsonRow[] : [];
  return <>
    <Link className="back-link" href="/operations/payments">← Back to payments</Link>
    <Notice message={detail.error} error />
    {detail.loading && !payment ? <p className="muted">Loading payment…</p> : !payment ? <EmptyState title="Payment not found" detail="No payment matches this ID." /> : <>
      <Panel title={String(payment.reference)} description="Payment record with settlement history, returns and persisted relationships.">
        <dl className="detail-list"><dt>Status</dt><dd><StateBadge value={payment.status} /></dd><dt>Amount</dt><dd>{money(Number(payment.amount_cents), String(payment.currency || 'USD'))}</dd><dt>Settled</dt><dd>{money(Number(payment.settled_cents), String(payment.currency || 'USD'))}</dd><dt>Returned</dt><dd>{money(Number(payment.returned_cents), String(payment.currency || 'USD'))}</dd><dt>Sender</dt><dd>{String(payment.sender_name)} · <span className="mono">{String(payment.sender_account_number || '—')}</span></dd><dt>Recipient</dt><dd>{String(payment.recipient_name)} · <span className="mono">{String(payment.recipient_account_number || '—')}</span></dd><dt>Description</dt><dd>{String(payment.description || '—')}</dd><dt>Created</dt><dd>{shortDate(payment.created_at)}</dd><dt>Completed</dt><dd>{shortDate(payment.completed_at)}</dd></dl>
        <div className="table-wrap" style={{ marginTop: 12 }}><table><thead><tr><th>Settlement reference</th><th>Settled</th><th>Returned</th><th>Tax</th><th>Fee</th><th>Status</th><th>Recorded</th></tr></thead><tbody>
          {settlements.map((row) => <tr key={String(row.id)}><td className="mono">{String(row.settlement_reference)}</td><td>{money(Number(row.settlement_amount_cents), String(row.currency || 'USD'))}</td><td>{money(Number(row.returned_amount_cents), String(row.currency || 'USD'))}</td><td>{money(Number(row.tax_total_cents), String(row.currency || 'USD'))}</td><td>{money(Number(row.fee_total_cents), String(row.currency || 'USD'))}</td><td><StateBadge value={row.status} /></td><td>{shortDate(row.created_at)}</td></tr>)}
          {!settlements.length && <tr><td colSpan={7}><span className="muted">No receiver settlements for this payment.</span></td></tr>}
        </tbody></table></div>
        <div className="table-wrap" style={{ marginTop: 14 }}><table><thead><tr><th>Return reference</th><th>Amount</th><th>Journal</th><th>Recorded</th></tr></thead><tbody>
          {returns.map((row) => <tr key={String(row.id)}><td className="mono">{String(row.reference)}</td><td>{money(Number(row.amount_cents), String(row.currency || 'USD'))}</td><td className="mono">{String(row.journal_transaction_id)}</td><td>{shortDate(row.created_at)}</td></tr>)}
          {!returns.length && <tr><td colSpan={4}><span className="muted">No returns for this payment.</span></td></tr>}
        </tbody></table></div>
        {relationships.length > 0 && <div className="table-wrap" style={{ marginTop: 14 }}><table><thead><tr><th>Relationship</th><th>Source</th><th>Target</th><th>Recorded</th></tr></thead><tbody>
          {relationships.map((row, index) => <tr key={`${String(row.source_id)}-${String(row.target_id)}-${index}`}><td>{String(row.relationship).replaceAll('_', ' ')}</td><td className="mono">{String(row.source_type)} {String(row.source_id).slice(0, 8)}</td><td className="mono">{String(row.target_type)} {String(row.target_id).slice(0, 8)}</td><td>{shortDate(row.created_at)}</td></tr>)}
        </tbody></table></div>}
      </Panel>
      <FlowSection request={request} path={`/api/v1/ops/payments/${encodeURIComponent(id)}/flow`} title="Payment flow" description="This payment across sender, receiver, settlement, return and journal records." />
    </>}
  </>;
}

function SettlementQueue({ resource }: { resource: ReturnType<typeof useApiRows> }) {
  const [selected, setSelected] = useState<JsonRow | null>(null);
  return <><Notice message={resource.error} error /><Panel title="Settlement review queue" description="Read-only review of simulated settlements. Operations cannot approve or reject from this workspace." count={resource.rows.filter((row) => ['pending_review', 'on_hold', 'information_requested'].includes(String(row.status))).length}>
    <SearchTable rows={resource.rows} columns={[
      { key: 'created_at', label: 'Created', render: (row) => shortDate(row.created_at) }, { key: 'business_name', label: 'Sender business' },
      { key: 'payment_reference', label: 'Payment reference', render: (row) => <span className="mono">{String(row.payment_reference)}</span> },
      { key: 'recipient_name', label: 'Recipient' },
      { key: 'settlement_amount_cents', label: 'Settlement amount', render: (row) => money(Number(row.settlement_amount_cents), String(row.currency || 'USD')) },
      { key: 'status', label: 'Review status', render: (row) => <StateBadge value={row.status} /> },
      { key: 'actions', label: 'Details', render: (row) => <button className="text-button" onClick={() => setSelected(row)}>View details</button> },
    ]} emptyTitle="No settlements to review" emptyDetail="Completed simulated payments appear here for read-only inspection." />
  </Panel>
  {selected && <div className="modal-backdrop" role="presentation"><section className="panel confirmation-modal" role="dialog" aria-modal="true" aria-labelledby="settlement-title">
    <p className="eyebrow">Operations · Settlement record</p><h2 id="settlement-title">Settlement details</h2>
    <p className="notice">{String(selected.settlement_type)}. Review is read-only; a Ledgerly record is not external bank settlement evidence.</p>
    <dl className="detail-list"><dt>Payment reference</dt><dd className="mono">{String(selected.payment_reference)}</dd><dt>Sender</dt><dd>{String(selected.business_name)} · {String(selected.account_number)}</dd><dt>Recipient</dt><dd>{String(selected.recipient_name)} · {String(selected.recipient_account_mask)}</dd><dt>Original status</dt><dd><StateBadge value={selected.payment_status} /></dd><dt>Purpose</dt><dd>{String(selected.purpose || '—')}</dd><dt>Payment amount</dt><dd>{money(Number(selected.amount_cents), String(selected.currency || 'USD'))}</dd><dt>Settlement amount</dt><dd>{money(Number(selected.settlement_amount_cents), String(selected.currency || 'USD'))}</dd><dt>Transaction fees</dt><dd>{money(Number(selected.fee_cents), String(selected.currency || 'USD'))}</dd><dt>Taxable amount</dt><dd>{money(Number(selected.taxable_amount_cents || 0), String(selected.currency || 'USD'))}</dd><dt>Tax breakdown</dt><dd>{Array.isArray(selected.tax_components) && selected.tax_components.length ? JSON.stringify(selected.tax_components) : 'No configured tax applied'}</dd><dt>Total settlement</dt><dd>{money(Number(selected.settlement_amount_cents) - Number(selected.fee_cents) + Number(selected.tax_cents), String(selected.currency || 'USD'))}</dd><dt>Settlement date</dt><dd>{shortDate(selected.reviewed_at || selected.created_at)}</dd><dt>Settlement reference</dt><dd className="mono">{String(selected.settlement_reference)}</dd><dt>Provider reference</dt><dd className="mono">{String(selected.settlement_provider_reference || selected.provider_reference || '—')}</dd><dt>Supporting invoice</dt><dd>{String(selected.supporting_invoice || 'Not attached')}</dd><dt>Evidence</dt><dd>{String(selected.evidence_reference || 'Not attached')}</dd><dt>Reviewer reason</dt><dd>{String(selected.action_reason || 'Not yet reviewed')}</dd></dl>
    <div className="confirmation-actions"><button type="button" className="secondary" onClick={() => setSelected(null)}>Close</button></div>
  </section></div>}
  </>;
}

function Reconciliation({ request }: { request: APIRequest }) {
  const cases = useApiRows(request, '/api/v1/ops/reconciliation/cases', 'cases');
  const runs = useApiRows(request, '/api/v1/ops/reconciliation/runs', 'runs');
  const latest = runs.rows[0];
  const summary = (latest && typeof latest.summary === 'object' && latest.summary ? latest.summary : {}) as Record<string, unknown>;
  const labels: Record<string, string> = {
    matched: 'Matched (exact)', missing_internal: 'Unmatched external', missing_external: 'Unmatched internal',
    amount_mismatch: 'Amount mismatch', date_mismatch: 'Date mismatch', duplicate_external: 'Duplicate external',
    duplicate_internal: 'Duplicate internal', status_mismatch: 'Status mismatch',
  };
  const breakdown = Object.entries(labels)
    .map(([key, label]) => ({ key, label, count: Number(summary[key] ?? 0) }))
    .filter((entry) => entry.count > 0);
  return <>
    <Notice message={cases.error || runs.error} error />
    <Panel title="Reconciliation runs" description="Compare imported external activity to posted internal ledger transactions. Read-only for the operations role.">
      <div className="reconcile-banner"><div><b>Matching criteria</b><small>Exact cents and calendar day auto-match; near matches within tolerance (1 cent / 1 day by default) are classified as findings for reviewer attention. Findings never edit ledger records.</small></div></div>
      {latest
        ? <div className="reconcile-banner"><div><b>Latest run</b><small>Status {String(latest.status)} · {String(latest.findings)} findings · started {shortDate(latest.created_at)}</small></div></div>
        : <EmptyState title="No runs yet" detail="A reconciliation run appears here after the API starts or an authorized run completes." />}
      {breakdown.length > 0 && <div className="balance-grid ops-metrics">{breakdown.map((entry) => <article className="metric-card" key={entry.key}><span>{entry.label}</span><strong>{entry.count}</strong></article>)}</div>}
      <div className="balance-grid ops-metrics"><article className="metric-card"><span>Open findings</span><strong>{cases.rows.filter((row) => row.status !== 'resolved').length}</strong></article><article className="metric-card"><span>Resolved findings</span><strong>{cases.rows.filter((row) => row.status === 'resolved').length}</strong></article></div>
    </Panel>
    <CasesTable rows={cases.rows} />
  </>;
}

function Investigations({ path, request }: { path: string; request: APIRequest }) {
  const cases = useApiRows(request, '/api/v1/ops/reconciliation/cases', 'cases');
  const id = path.split('/').filter(Boolean).at(-1);
  const rows = id && id !== 'investigations' ? cases.rows.filter((row) => String(row.id) === id) : cases.rows.filter((row) => row.status !== 'resolved');
  return <><Notice message={cases.error} error /><Panel title={id && id !== 'investigations' ? 'Investigation details' : 'Open investigation queue'} description="Findings are read-only for the operations role; ledger corrections require a compensating entry." count={rows.length}><CasesTable rows={rows} /></Panel></>;
}

function CasesTable({ rows }: { rows: JsonRow[] }) {
  return <SearchTable rows={rows} columns={[
    { key: 'discrepancy_type', label: 'Finding', render: (row) => <StateBadge value={row.discrepancy_type} /> },
    { key: 'business_name', label: 'Business' }, { key: 'summary', label: 'Investigation note' },
    { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
    { key: 'actions', label: 'Resolution', render: (row) => row.status === 'resolved' ? String(row.resolution_notes || 'Resolved') : <span className="muted">Open · awaiting reviewer</span> },
  ]} emptyTitle="No findings" emptyDetail="Findings appear here after reconciliation runs elsewhere." />;
}

function Webhooks({ path, request }: { path: string; request: APIRequest }) {
  const resource = useApiRows(request, '/api/v1/ops/webhooks', 'webhook_events');
  const id = path.split('/').filter(Boolean).at(-1);
  const rows = id && id !== 'webhooks' ? resource.rows.filter((row) => String(row.id) === id) : resource.rows;
  return <Panel title="Webhook event log" description="Verified provider events and processing outcomes." count={resource.rows.length}>
    <Notice message={resource.error} error />
    <SearchTable rows={rows} columns={[
      { key: 'received_at', label: 'Received', render: (row) => shortDate(row.received_at) }, { key: 'provider', label: 'Provider' },
      { key: 'event_type', label: 'Event type' }, { key: 'provider_event_id', label: 'Provider event ID', render: (row) => <Link className="detail-trigger" href={`/operations/webhooks/${row.id}`}>{String(row.provider_event_id || row.id)}</Link> },
      { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
      { key: 'failure_reason', label: 'Failure details' }, { key: 'processed_at', label: 'Processed', render: (row) => shortDate(row.processed_at) },
    ]} emptyTitle="No webhook events" emptyDetail="Incoming provider events will appear here after they are received." />
  </Panel>;
}

function ExternalTransactions({ path, request }: { path: string; request: APIRequest }) {
  const resource = useApiRows(request, '/api/v1/ops/external-transactions', 'external_transactions');
  const id = path.split('/').filter(Boolean).at(-1);
  const rows = id && id !== 'external-records' ? resource.rows.filter((row) => String(row.id) === id) : resource.rows;
  return <Panel title="Imported bank activity" description="Plaid observations are stored separately and never post to customer ledgers." count={resource.rows.length}>
    <Notice message={resource.error} error />
    <SearchTable rows={rows} columns={[
      { key: 'transaction_date', label: 'Date', render: (row) => shortDate(row.transaction_date) }, { key: 'business_name', label: 'Business' },
      { key: 'bank_account', label: 'Bank account' }, { key: 'merchant_name', label: 'Merchant' }, { key: 'name', label: 'Description' },
      { key: 'amount_cents', label: 'Amount', render: (row) => money(Number(row.amount_cents), String(row.currency || 'USD')) },
      { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
      { key: 'provider_transaction_id', label: 'Provider reference', render: (row) => <Link className="detail-trigger" href={`/operations/external-records/${row.id}`}>{String(row.provider_transaction_id || row.id)}</Link> },
    ]} emptyTitle="No imported transactions" emptyDetail="Connect and sync a Plaid Sandbox institution to import external records." />
  </Panel>;
}

function Audit({ request }: { request: APIRequest }) {
  const resource = useApiRows(request, '/api/v1/ops/audit', 'audit_logs');
  return <Panel title="Operations audit log" description="Reviewer actions, including case resolutions and correction references." count={resource.rows.length}>
    <Notice message={resource.error} error />
    <SearchTable rows={resource.rows} columns={[
      { key: 'created_at', label: 'Time', render: (row) => shortDate(row.created_at) }, { key: 'actor_email', label: 'Reviewer' },
      { key: 'action', label: 'Action' }, { key: 'entity_type', label: 'Record type' }, { key: 'entity_id', label: 'Record ID' },
      { key: 'details', label: 'Notes' },
    ]} emptyTitle="No audit events" emptyDetail="Operations actions will be recorded here." />
  </Panel>;
}

function SearchTable({ rows, columns, emptyTitle, emptyDetail }: { rows: JsonRow[]; columns: { key: string; label: string; render?: (row: JsonRow) => React.ReactNode }[]; emptyTitle?: string; emptyDetail?: string }) {
  const [search, setSearch] = useState('');
  const [page, setPage] = useState(0);
  const filtered = useMemo(() => rows.filter((row) => JSON.stringify(row).toLowerCase().includes(search.trim().toLowerCase())), [rows, search]);
  const pageRows = filtered.slice(page * 25, page * 25 + 25);
  return <><div className="ops-toolbar"><input aria-label="Search records" value={search} onChange={(event) => { setSearch(event.target.value); setPage(0); }} placeholder="Search records…" /></div><DataTable rows={pageRows} columns={columns} emptyTitle={emptyTitle || 'No matching records'} emptyDetail={emptyDetail || 'Try a different search, or check back after activity is imported.'} /><div className="pagination"><span>{filtered.length ? `${page * 25 + 1}–${Math.min((page + 1) * 25, filtered.length)} of ${filtered.length}` : '0 records'}</span><button className="secondary compact" disabled={page === 0} onClick={() => setPage((current) => current - 1)}>Previous</button><button className="secondary compact" disabled={(page + 1) * 25 >= filtered.length} onClick={() => setPage((current) => current + 1)}>Next</button></div></>;
}

function operationsScreen(path: string) {
  if (path.startsWith('/operations/users/')) return { key: 'user-detail', title: 'User explorer', description: 'Identity, accounts, lifetime totals and linked financial records for one user.' };
  if (path === '/operations/users') return { key: 'users', title: 'User financial explorer', description: 'Search users by identity, account, payment or journal reference.' };
  if (path.startsWith('/operations/businesses')) return { key: 'businesses', title: 'Businesses', description: 'Browse fictional businesses and their registered status.' };
  if (path.startsWith('/operations/accounts')) return { key: 'accounts', title: 'Business accounts', description: 'Inspect ledger balances, active holds, and available funds.' };
  if (path.startsWith('/operations/transactions')) return { key: 'transactions', title: 'Transactions', description: 'Search posted journals across the workspace.' };
  if (path.startsWith('/operations/cards')) return { key: 'cards', title: 'Card event timeline', description: 'Inspect authorizations, settlements, holds, and reversals.' };
  if (path.startsWith('/operations/payments')) return { key: 'payments', title: 'Payment monitoring', description: 'Review outgoing payment states and their journal references.' };
  if (path.startsWith('/operations/reconciliation')) return { key: 'reconciliation', title: 'Reconciliation', description: 'Compare imported bank activity with internal postings.' };
  if (path.startsWith('/operations/investigations')) return { key: 'investigations', title: 'Investigations', description: 'Review discrepancy findings and document resolution notes.' };
  if (path.startsWith('/operations/webhooks')) return { key: 'webhooks', title: 'Webhook events', description: 'Inspect verified provider events and processing errors.' };
  if (path.startsWith('/operations/external-records')) return { key: 'external', title: 'External bank transactions', description: 'Review imported financial data separately from the internal ledger.' };
  if (path.startsWith('/operations/audit')) return { key: 'audit', title: 'Audit log', description: 'Review operations actions and case resolution records.' };
  return { key: 'overview', title: 'Operations overview', description: 'Workspace activity, open cases, and account balances.' };
}
