'use client';

import { FormEvent, useMemo, useState } from 'react';
import Link from 'next/link';
import { APIRequest, DataTable, EmptyState, JsonRow, money, Notice, PageHeading, Panel, shortDate, StateBadge, StatCards, useApiObject, useApiRows, WorkspaceFrame } from './components';

export default function OperationsPages({ path, request, onLogout }: { path: string; request: APIRequest; onLogout: () => void }) {
  const screen = operationsScreen(path);
  return <WorkspaceFrame role="ops" title="Operations review" onLogout={onLogout}>
    <PageHeading eyebrow="Operations" title={screen.title} description={screen.description} />
    <OperationsScreen screen={screen.key} path={path} request={request} />
  </WorkspaceFrame>;
}

function OperationsScreen({ screen, path, request }: { screen: string; path: string; request: APIRequest }) {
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
  const rows = id && id !== 'transactions' ? resource.rows.filter((row) => String(row.id) === id) : resource.rows;
  return <Panel title="All posted transactions" description="Each journal is balanced and linked to a reference and account." count={resource.rows.length}>
    <Notice message={resource.error} error />
    <SearchTable rows={rows} columns={[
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
  const id = path.split('/').filter(Boolean).at(-1);
  const rows = id && id !== 'payments' ? resource.rows.filter((row) => String(row.id) === id) : resource.rows;
  return <><Panel title={id && id !== 'payments' ? 'Payment details' : 'Payment monitoring'} description="Internal simulator status and associated journal references." count={resource.rows.length}>
    <Notice message={resource.error} error />
    <SearchTable rows={rows} columns={[
      { key: 'created_at', label: 'Created', render: (row) => shortDate(row.created_at) }, { key: 'business_name', label: 'Business' },
      { key: 'recipient_name', label: 'Recipient', render: (row) => <Link className="detail-trigger" href={`/operations/payments/${row.id}`}>{String(row.recipient_name)}</Link> }, { key: 'reference', label: 'Payment reference' },
      { key: 'amount_cents', label: 'Amount', render: (row) => money(Number(row.amount_cents), String(row.currency || 'USD')) },
      { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
      { key: 'journal_transaction_id', label: 'Journal ID', render: (row) => <span className="mono">{String(row.journal_transaction_id || '—')}</span> },
    ]} emptyTitle="No payments" emptyDetail="Outgoing payments will appear here." />
  </Panel><SettlementQueue resource={settlements} request={request} /></>;
}

function SettlementQueue({ resource, request }: { resource: ReturnType<typeof useApiRows>; request: APIRequest }) {
  const [selected, setSelected] = useState<JsonRow | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!selected) return;
    const values = new FormData(event.currentTarget);
    const submittedAction = String((event.nativeEvent as SubmitEvent).submitter ? ((event.nativeEvent as SubmitEvent).submitter as HTMLButtonElement).value : '');
    if (!['approve', 'reject', 'hold', 'request_information'].includes(submittedAction)) return;
    setBusy(true); setError(''); setNotice('');
    try {
      const response = await request(`/api/v1/ops/settlements/${selected.id}/action`, { method: 'POST', body: JSON.stringify({ action: submittedAction, reason: String(values.get('reason')), evidence_reference: String(values.get('evidence')) }) });
      setNotice(String(response.note || `Settlement ${submittedAction.replaceAll('_', ' ')} recorded.`)); setSelected(null); resource.reload();
    } catch (cause) { setError((cause as Error).message); }
    finally { setBusy(false); }
  };
  return <><Notice message={resource.error || error} error /><Notice message={notice} /><Panel title="Settlement review queue" description="Operator decisions are recorded for the payment. Approvals do not prove that external funds settled." count={resource.rows.filter((row) => ['pending_review', 'on_hold', 'information_requested'].includes(String(row.status))).length}>
    <SearchTable rows={resource.rows} columns={[
      { key: 'created_at', label: 'Created', render: (row) => shortDate(row.created_at) }, { key: 'business_name', label: 'Sender business' },
      { key: 'payment_reference', label: 'Payment reference', render: (row) => <span className="mono">{String(row.payment_reference)}</span> },
      { key: 'recipient_name', label: 'Recipient' },
      { key: 'settlement_amount_cents', label: 'Settlement amount', render: (row) => money(Number(row.settlement_amount_cents), String(row.currency || 'USD')) },
      { key: 'status', label: 'Review status', render: (row) => <StateBadge value={row.status} /> },
      { key: 'actions', label: 'Review', render: (row) => ['pending_review', 'on_hold', 'information_requested'].includes(String(row.status)) ? <button className="text-button" onClick={() => { setSelected(row); setError(''); }}>Review details</button> : String(row.action_reason || 'Reviewed') },
    ]} emptyTitle="No settlements to review" emptyDetail="Completed simulated payments appear here for an operations decision." />
  </Panel>
  {selected && <div className="modal-backdrop" role="presentation"><section className="panel confirmation-modal" role="dialog" aria-modal="true" aria-labelledby="settlement-title">
    <p className="eyebrow">Operations · Settlement review</p><h2 id="settlement-title">Review settlement details</h2>
    <p className="notice">{String(selected.settlement_type)}. A Ledgerly review decision is not external bank settlement evidence.</p>
    <dl className="detail-list"><dt>Payment reference</dt><dd className="mono">{String(selected.payment_reference)}</dd><dt>Sender</dt><dd>{String(selected.business_name)} · {String(selected.account_number)}</dd><dt>Recipient</dt><dd>{String(selected.recipient_name)} · {String(selected.recipient_account_mask)}</dd><dt>Original status</dt><dd><StateBadge value={selected.payment_status} /></dd><dt>Purpose</dt><dd>{String(selected.purpose || '—')}</dd><dt>Payment amount</dt><dd>{money(Number(selected.amount_cents), String(selected.currency || 'USD'))}</dd><dt>Settlement amount</dt><dd>{money(Number(selected.settlement_amount_cents), String(selected.currency || 'USD'))}</dd><dt>Transaction fees</dt><dd>{money(Number(selected.fee_cents), String(selected.currency || 'USD'))}</dd><dt>Taxable amount</dt><dd>{money(Number(selected.taxable_amount_cents || 0), String(selected.currency || 'USD'))}</dd><dt>Tax breakdown</dt><dd>{Array.isArray(selected.tax_components) && selected.tax_components.length ? JSON.stringify(selected.tax_components) : 'No configured tax applied'}</dd><dt>Total settlement</dt><dd>{money(Number(selected.settlement_amount_cents) - Number(selected.fee_cents) + Number(selected.tax_cents), String(selected.currency || 'USD'))}</dd><dt>Settlement date</dt><dd>{shortDate(selected.reviewed_at || selected.created_at)}</dd><dt>Settlement reference</dt><dd className="mono">{String(selected.settlement_reference)}</dd><dt>Provider reference</dt><dd className="mono">{String(selected.settlement_provider_reference || selected.provider_reference || '—')}</dd><dt>Supporting invoice</dt><dd>{String(selected.supporting_invoice || 'Not attached')}</dd><dt>Evidence</dt><dd>{String(selected.evidence_reference || 'Not attached')}</dd></dl>
    <form onSubmit={submit} className="settlement-action-form"><label>Reviewer reason<input name="reason" minLength={3} maxLength={2000} required placeholder="Record what you checked and why" /></label><label>Evidence reference<input name="evidence" maxLength={300} placeholder="Bank/provider record ID; required to approve" /></label>
      <div className="confirmation-actions"><button type="button" className="secondary" disabled={busy} onClick={() => setSelected(null)}>Cancel</button><button type="submit" value="hold" className="secondary" disabled={busy}>Put on hold</button><button type="submit" value="request_information" className="secondary" disabled={busy}>Request information</button><button type="submit" value="reject" className="secondary" disabled={busy}>Reject</button><button type="submit" value="approve" className="primary" disabled={busy}>{busy ? 'Saving…' : 'Confirm settlement review'}</button></div>
      {error && <p className="inline-error" role="alert">{error}</p>}
    </form>
  </section></div>}
  </>;
}

function Reconciliation({ request }: { request: APIRequest }) {
  const cases = useApiRows(request, '/api/v1/ops/reconciliation/cases', 'cases');
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const run = async () => {
    setBusy(true); setError(''); setNotice('');
    try { const result = await request('/api/v1/ops/reconciliation/runs', { method: 'POST', body: '{}' }); setNotice(`Run complete. ${String(result.findings ?? 0)} findings created.`); cases.reload(); }
    catch (cause) { setError((cause as Error).message); }
    finally { setBusy(false); }
  };
  return <>
    <Notice message={cases.error || error} error /><Notice message={notice} />
    <Panel title="Reconciliation runs" description="Compare imported external activity to posted internal ledger transactions." action={<button className="primary compact" disabled={busy} onClick={run}>{busy ? 'Running…' : 'Run reconciliation'}</button>}>
      <div className="reconcile-banner"><div><b>Matching criteria</b><small>Amount in cents, currency, transaction date and status. Findings are review candidates; they never edit ledger records.</small></div></div>
      <div className="balance-grid ops-metrics"><article className="metric-card"><span>Open findings</span><strong>{cases.rows.filter((row) => row.status !== 'resolved').length}</strong></article><article className="metric-card"><span>Resolved findings</span><strong>{cases.rows.filter((row) => row.status === 'resolved').length}</strong></article></div>
    </Panel>
    <CasesTable rows={cases.rows} request={request} reload={cases.reload} />
  </>;
}

function Investigations({ path, request }: { path: string; request: APIRequest }) {
  const cases = useApiRows(request, '/api/v1/ops/reconciliation/cases', 'cases');
  const id = path.split('/').filter(Boolean).at(-1);
  const rows = id && id !== 'investigations' ? cases.rows.filter((row) => String(row.id) === id) : cases.rows.filter((row) => row.status !== 'resolved');
  return <><Notice message={cases.error} error /><Panel title={id && id !== 'investigations' ? 'Investigation details' : 'Open investigation queue'} description="Resolve every finding with reviewer notes; ledger corrections require a separate compensating entry." count={rows.length}><CasesTable rows={rows} request={request} reload={cases.reload} /></Panel></>;
}

function CasesTable({ rows, request, reload }: { rows: JsonRow[]; request: APIRequest; reload: () => void }) {
  return <SearchTable rows={rows} columns={[
    { key: 'discrepancy_type', label: 'Finding', render: (row) => <StateBadge value={row.discrepancy_type} /> },
    { key: 'business_name', label: 'Business' }, { key: 'summary', label: 'Investigation note' },
    { key: 'status', label: 'Status', render: (row) => <StateBadge value={row.status} /> },
    { key: 'actions', label: 'Reviewer action', render: (row) => row.status === 'resolved' ? String(row.resolution_notes || 'Resolved') : <ResolveCase row={row} request={request} reload={reload} /> },
  ]} emptyTitle="No findings" emptyDetail="Run reconciliation after importing external transactions." />;
}

function ResolveCase({ row, request, reload }: { row: JsonRow; request: APIRequest; reload: () => void }) {
  const [notes, setNotes] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const resolve = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault(); setBusy(true); setError('');
    try { await request(`/api/v1/ops/reconciliation/cases/${row.id}/resolve`, { method: 'POST', body: JSON.stringify({ notes }) }); setNotes(''); reload(); }
    catch (cause) { setError((cause as Error).message); }
    finally { setBusy(false); }
  };
  return <form className="resolve-form" onSubmit={resolve}><input aria-label="Resolution notes" value={notes} onChange={(event) => setNotes(event.target.value)} minLength={3} maxLength={2000} required placeholder="Document your resolution" /><button className="text-button" disabled={busy}>{busy ? 'Saving…' : 'Resolve'}</button>{error && <small className="inline-error">{error}</small>}</form>;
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
