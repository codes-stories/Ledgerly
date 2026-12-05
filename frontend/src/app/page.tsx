'use client';

import { FormEvent, useCallback, useEffect, useMemo, useState } from 'react';
import Link from 'next/link';
import IntegrationsPanel from './integrations-panel';

type Account = { id: string; business_id: string; account_number: string; currency: string; status: string };
type Balance = { ledger_balance_cents: number; active_holds_cents: number; available_balance_cents: number; currency: string };
type Transaction = { id: string; reference: string; transaction_type: string; description: string; amount_cents: number; direction: string; currency: string; created_at: string };
type Card = { id: string; last4: string; status: string };
type CardTransaction = { id: string; card_id: string; merchant: string; authorized_amount_cents: number; settled_amount_cents: number; active_hold_cents: number; currency: string; status: string };
type Payment = { id: string; reference: string; recipient_name: string; recipient_account_mask: string; amount_cents: number; currency: string; status: string; active_hold_cents: number };
type Role = 'owner' | 'ops';
type OpsRow = Record<string, unknown>;

const API = process.env.NEXT_PUBLIC_API_URL || 'http://localhost:8080';
const money = (cents: number, currency = 'USD') => new Intl.NumberFormat('en-US', { style: 'currency', currency }).format(cents / 100);
const date = (value: string) => new Date(value).toLocaleString('en-US', { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' });
const dollarsToCents = (value: FormDataEntryValue | null) => {
  const match = typeof value === 'string' ? /^(\d+)(?:\.(\d{1,2}))?$/.exec(value.trim()) : null;
  if (!match) throw new Error('Enter a valid amount with at most two decimal places.');
  const whole = Number.parseInt(match[1], 10);
  const fraction = Number.parseInt((match[2] || '').padEnd(2, '0') || '0', 10);
  const cents = whole * 100 + fraction;
  if (!Number.isSafeInteger(cents) || cents <= 0) throw new Error('Amount must be a positive number of cents.');
  return cents;
};
const positiveCents = (value: FormDataEntryValue | null) => {
  const cents = typeof value === 'string' && /^\d+$/.test(value) ? Number.parseInt(value, 10) : NaN;
  if (!Number.isSafeInteger(cents) || cents <= 0) throw new Error('Enter a positive integer amount in cents.');
  return cents;
};

export default function Home() {
  const [token, setToken] = useState('');
  const [role, setRole] = useState<Role>('owner');
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [accountID, setAccountID] = useState('');
  const [balance, setBalance] = useState<Balance | null>(null);
  const [transactions, setTransactions] = useState<Transaction[]>([]);
  const [cards, setCards] = useState<Card[]>([]);
  const [cardTransactions, setCardTransactions] = useState<CardTransaction[]>([]);
  const [payments, setPayments] = useState<Payment[]>([]);
  const [opsData, setOpsData] = useState<Record<string, unknown>>({});
  const [detail, setDetail] = useState<Transaction | null>(null);
  const [showStatement, setShowStatement] = useState(false);
  const [mode, setMode] = useState<'login' | 'register'>('login');
  const [route, setRoute] = useState('');
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState('');

  const request = useCallback(async (path: string, options: RequestInit = {}): Promise<Record<string, unknown>> => {
    const response = await fetch(`${API}${path}`, { ...options, headers: { ...(token ? { Authorization: `Bearer ${token}` } : {}), ...(options.body ? { 'Content-Type': 'application/json' } : {}), ...options.headers } });
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(typeof body.error === 'string' ? body.error : `Request failed (${response.status})`);
    return body;
  }, [token]);

  const refresh = useCallback(async (aid = accountID) => {
    if (!token) return;
    if (role === 'ops') {
      const [overview, business, accts, tx, cardRows, payRows, webhooks, external, cases, audit] = await Promise.all([
        request('/api/v1/ops/overview'), request('/api/v1/ops/businesses'), request('/api/v1/ops/accounts'), request('/api/v1/ops/transactions'), request('/api/v1/ops/cards'), request('/api/v1/ops/payments'), request('/api/v1/ops/webhooks'), request('/api/v1/ops/external-transactions'), request('/api/v1/ops/reconciliation/cases'), request('/api/v1/ops/audit'),
      ]);
      setOpsData({ overview, business, accts, tx, cardRows, payRows, webhooks, external, cases, audit });
      return;
    }
    const { accounts: rows = [] } = await request('/api/v1/accounts/') as { accounts: Account[] };
    setAccounts(rows);
    const selected = rows.find((account: Account) => account.id === aid) || rows[0];
    if (!selected) { setAccountID(''); return; }
    setAccountID(selected.id);
    const [b, t, c, ct, p] = await Promise.all([
      request(`/api/v1/accounts/${selected.id}/balance`) as Promise<Balance>, request(`/api/v1/accounts/${selected.id}/transactions`) as Promise<{ transactions: Transaction[] }>, request(`/api/v1/accounts/${selected.id}/cards/`) as Promise<{ cards: Card[] }>, request(`/api/v1/accounts/${selected.id}/card-transactions`) as Promise<{ card_transactions: CardTransaction[] }>, request(`/api/v1/accounts/${selected.id}/payments`) as Promise<{ payments: Payment[] }>,
    ]);
    setBalance(b); setTransactions(t.transactions || []); setCards(c.cards || []); setCardTransactions(ct.card_transactions || []); setPayments(p.payments || []);
  }, [accountID, request, role, token]);

  useEffect(() => {
    const savedToken = window.localStorage.getItem('ledgerly-token') || '';
    const currentPath = window.location.pathname;
    const inferredRole = currentPath.startsWith('/operations') ? 'ops' : 'owner';
    const savedRole = (window.localStorage.getItem('ledgerly-role') || inferredRole) as Role;
    setToken(savedToken); setRole(savedRole);
    setRoute(currentPath);
    if (currentPath === '/register') setMode('register');
  }, []);
  useEffect(() => { if (token) refresh().catch((error: Error) => setNotice(error.message)); }, [token, role]);
  useEffect(() => {
    if (!token) return;
    if (role === 'ops') {
      const target = route === '/operations/businesses' ? 'business-list' : route === '/operations/investigations' ? 'investigations' : 'ops-review';
      requestAnimationFrame(() => document.getElementById(target)?.scrollIntoView({ block: 'start' }));
      return;
    }
    if (route === '/business/statement') { setShowStatement(true); return; }
    if (route.startsWith('/business/transactions/')) {
      const transactionID = route.split('/').pop();
      const selected = transactions.find((transaction) => transaction.id === transactionID);
      if (selected) setDetail(selected);
    }
    const target = businessTarget(route);
    if (target) requestAnimationFrame(() => document.getElementById(target)?.scrollIntoView({ block: 'start' }));
  }, [route, token, role, transactions]);

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault(); setBusy(true); setNotice('');
    const data = new FormData(event.currentTarget);
    const payload: Record<string, string> = { email: String(data.get('email')), password: String(data.get('password')) };
    let endpoint = role === 'ops' ? '/api/v1/auth/ops-login' : '/api/v1/auth/login';
    if (mode === 'register' && role === 'owner') {
      endpoint = '/api/v1/auth/register'; payload.full_name = String(data.get('full_name')); payload.business_name = String(data.get('business_name'));
    }
    try {
      const response = await fetch(`${API}${endpoint}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload) });
      const result = await response.json(); if (!response.ok) throw new Error(result.error || 'Sign in failed');
      setToken(result.access_token); setRole(result.role); window.localStorage.setItem('ledgerly-token', result.access_token); window.localStorage.setItem('ledgerly-role', result.role); const home = result.role === 'ops' ? '/operations/overview' : '/business/overview'; window.history.replaceState({}, '', home); setRoute(home); setNotice('');
    } catch (error) { setNotice((error as Error).message); } finally { setBusy(false); }
  };

  const perform = async (event: FormEvent<HTMLFormElement>, action: (data: FormData) => Promise<void>) => {
    event.preventDefault(); setBusy(true); setNotice('');
    try { await action(new FormData(event.currentTarget)); await refresh(); setNotice('Your request completed successfully.'); }
    catch (error) { setNotice((error as Error).message); }
    finally { setBusy(false); }
  };

  const account = useMemo(() => accounts.find((item) => item.id === accountID), [accounts, accountID]);
  const downloadStatement = () => {
    const csv = ['date,reference,type,description,direction,amount_cents,currency', ...transactions.map((t) => [t.created_at,t.reference,t.transaction_type,`"${t.description.replaceAll('"','""')}"`,t.direction,String(t.amount_cents),t.currency].join(','))].join('\n');
    const url = URL.createObjectURL(new Blob([csv], { type: 'text/csv;charset=utf-8' }));
    const link = document.createElement('a'); link.href = url; link.download = `ledgerly-statement-${account?.account_number || 'account'}.csv`; link.click(); URL.revokeObjectURL(url);
  };
  const cardEvent = async (transaction: CardTransaction, event: 'settle' | 'reverse') => {
    const entered = event === 'settle' ? window.prompt('Settlement amount in cents', String(transaction.authorized_amount_cents)) : '0';
    if (entered === null) return;
    const cents = event === 'settle' ? positiveCents(entered) : 0;
    try {
      await request(`/api/v1/accounts/${accountID}/card-transactions/${transaction.id}/${event}`, { method: 'POST', body: JSON.stringify({ provider_event_id: `${event}-${crypto.randomUUID()}`, ...(event === 'settle' ? { amount_cents: cents } : {}) }) });
      await refresh(); setNotice(`Card ${event} event recorded.`);
    } catch (error) { setNotice((error as Error).message); }
  };
  const setCardStatus = async (card: Card, status: 'freeze' | 'unfreeze') => {
    try { await request(`/api/v1/accounts/${accountID}/cards/${card.id}/${status}`, { method: 'POST', body: '{}' }); await refresh(); setNotice(`Card ${status === 'freeze' ? 'frozen' : 'unfrozen'}.`); }
    catch (error) { setNotice((error as Error).message); }
  };
  const setPaymentStatus = async (payment: Payment, action: 'complete' | 'return') => {
    const label = action === 'complete' ? 'complete the simulated transfer' : 'record a simulated return';
    if (!window.confirm(`Do you want to ${label} for ${payment.recipient_name}?`)) return;
    setBusy(true);
    try { await request(`/api/v1/accounts/${accountID}/payments/${payment.id}/${action}`, { method: 'POST', body: JSON.stringify({ provider_event_id: `${action}-${crypto.randomUUID()}` }) }); await refresh(); setNotice(`Payment ${action === 'complete' ? 'completed' : 'returned'} in the simulator.`); }
    catch (error) { setNotice((error as Error).message); }
    finally { setBusy(false); }
  };
  if (!token) return <main className="auth-shell"><header className="brand"><span className="brand-mark">L</span><span>Ledgerly</span><span className="tagline">Every dollar, accounted for.</span></header><section className="auth-card"><p className="eyebrow">Business finance workspace</p><h1>{mode === 'register' ? 'Create your business account' : 'Welcome back'}</h1><p className="muted">See every balance change, payment, and card event in one place.</p><div className="segmented"><button className={role === 'owner' ? 'selected' : ''} onClick={() => setRole('owner')}>Business owner</button><button className={role === 'ops' ? 'selected' : ''} onClick={() => { setRole('ops'); setMode('login'); }}>Operations</button></div><form onSubmit={submit} className="form-stack">{mode === 'register' && role === 'owner' && <><label>Full name<input name="full_name" required autoComplete="name" /></label><label>Business name<input name="business_name" required /></label></>}<label>Email<input name="email" type="email" required autoComplete="email" /></label><label>Password<input name="password" type="password" required autoComplete={mode === 'register' ? 'new-password' : 'current-password'} /></label><button className="primary" disabled={busy}>{busy ? 'Please wait…' : mode === 'register' ? 'Create account' : role === 'ops' ? 'Sign in to operations' : 'Sign in'}</button></form>{role === 'owner' && <button className="text-button" onClick={() => setMode(mode === 'login' ? 'register' : 'login')}>{mode === 'login' ? 'Create a business account' : 'I already have an account'}</button>}{notice && <p className="notice error">{notice}</p>}</section><p className="footnote">Simulated banking environment · Fictional customer data · USD</p></main>;

  if (role === 'ops') return <main className="app-shell"><Header onLogout={() => logout(setToken)} name="Operations review" links={opsLinks} /><section className="content"><div id="ops-overview" className="page-heading"><div><p className="eyebrow">Operations</p><h1>{route.startsWith('/operations') ? opsPageTitle(route) : 'Review the full ledger'}</h1><p className="muted">Cross-business account activity, imported records, and open investigations.</p></div><button className="primary compact" onClick={async () => { try { const result = await request('/api/v1/ops/reconciliation/runs', { method: 'POST', body: '{}' }); setNotice(`Reconciliation complete · ${result.findings} findings`); await refresh(); } catch (error) { setNotice((error as Error).message); } }}>Run reconciliation</button></div>{notice && <p className="notice" role="status">{notice}</p>}<OpsDashboard data={opsData} request={request} refresh={refresh} initialTab={opsTab(route)} /></section></main>;

  return <main className="app-shell"><Header onLogout={() => logout(setToken)} name={account?.account_number || 'Business account'} links={ownerLinks} /><section id="overview" className="content"><div className="page-heading"><div><p className="eyebrow">Business overview</p><h1>{route.startsWith('/business') ? businessPageTitle(route) : 'Good business starts with a clear balance.'}</h1><p className="muted">Your money, account activity, and outgoing payments at a glance.</p></div><div className="heading-actions"><button className="secondary compact" onClick={() => setShowStatement(true)}>View statement</button>{accounts.length > 1 && <select aria-label="Choose account" value={accountID} onChange={(e) => refresh(e.target.value)}>{accounts.map((a) => <option key={a.id} value={a.id}>{a.account_number}</option>)}</select>}</div></div>{notice && <p className="notice" role="status">{notice}</p>}
    {balance && <section className="balance-grid"><article className="balance-card"><span>Available balance</span><strong>{money(balance.available_balance_cents, balance.currency)}</strong><small>Ready to spend or send</small></article><article className="metric-card"><span>Ledger balance</span><strong>{money(balance.ledger_balance_cents, balance.currency)}</strong><small>Posted account activity</small></article><article className="metric-card"><span>Pending holds</span><strong>{money(balance.active_holds_cents, balance.currency)}</strong><small>Reserved for pending activity</small></article></section>}
    <div id="activity" className="dashboard-grid"><section className="panel activity-panel"><div className="panel-heading"><div><h2>Recent activity</h2><p>Posted changes to your account balance</p></div><span className="count">{transactions.length}</span></div>{transactions.length ? <div className="table-wrap"><table><thead><tr><th>Transaction</th><th>Reference</th><th>Date</th><th className="right">Amount</th></tr></thead><tbody>{transactions.map((t) => <tr key={t.id}><td><button className="detail-trigger" onClick={() => setDetail(t)}>{t.description}</button><small>{t.transaction_type.replaceAll('_', ' ')}</small></td><td className="mono">{t.reference}</td><td>{date(t.created_at)}</td><td className={`right amount ${t.direction}`}>{t.direction === 'debit' ? '−' : '+'}{money(t.amount_cents, t.currency)}</td></tr>)}</tbody></table></div> : <Empty title="No posted activity yet" text="Fund your account to see your first balance entry here." />}</section>
    <aside className="side-column"><section className="panel"><div className="panel-heading"><div><h2>Quick actions</h2><p>Available funds: {balance ? money(balance.available_balance_cents) : '—'}</p></div></div><form className="inline-form" onSubmit={(e) => perform(e, async (d) => { await request(`/api/v1/accounts/${accountID}/fund`, { method: 'POST', headers: { 'Idempotency-Key': `demo-${crypto.randomUUID()}` }, body: JSON.stringify({ amount_cents: dollarsToCents(d.get('amount')) }) }); })}><label>Demo funding amount<input name="amount" inputMode="decimal" placeholder="500.00" required /></label><button className="primary" disabled={busy}>Add sandbox funds</button><small>Demo funding is simulated. Stripe funding can be initiated via the API.</small></form><div className="divider"/><form className="inline-form" onSubmit={(e) => perform(e, async (d) => { await request(`/api/v1/accounts/${accountID}/payments`, { method: 'POST', headers: { 'Idempotency-Key': `pay-${crypto.randomUUID()}` }, body: JSON.stringify({ recipient_name: d.get('recipient'), recipient_account_mask: d.get('mask'), amount_cents: dollarsToCents(d.get('pay_amount')) }) }); })}><h3>Send a payment</h3><label>Recipient<input name="recipient" required placeholder="Northstar Supply Co." /></label><label>Account number ending<input name="mask" required placeholder="•••• 1842" /></label><label>Amount<input name="pay_amount" inputMode="decimal" required placeholder="0.00" /></label><button className="secondary" disabled={busy}>Review and reserve payment</button><small>Outbound transfers run through the internal simulator.</small></form></section></aside>
    <section id="cards" className="panel"><div className="panel-heading"><div><h2>Cards</h2><p>Authorizations reserve funds; settlements post the final purchase.</p></div><button className="secondary compact" onClick={async () => { try { await request(`/api/v1/accounts/${accountID}/cards/`, { method: 'POST', body: '{}' }); await refresh(); } catch (error) { setNotice((error as Error).message); } }}>Create demo card</button></div>{cards.length === 0 && <Empty title="No cards yet" text="Create a demo card to start reviewing its activity." />}{cards.map((card) => <div className="card-row" key={card.id}><span className="card-chip">▦</span><div><b>Ledgerly business card</b><small>•••• {card.last4} · {card.status}</small></div><button className="text-button" onClick={() => setCardStatus(card, card.status === 'active' ? 'freeze' : 'unfreeze')}>{card.status === 'active' ? 'Freeze card' : 'Unfreeze card'}</button><span className="pill">Simulator</span></div>)}{cards.length > 0 && <form className="card-simulator" onSubmit={(event) => perform(event, async (form) => { const cardIDValue = String(form.get('card_id')); await request(`/api/v1/accounts/${accountID}/cards/${cardIDValue}/authorize`, { method: 'POST', body: JSON.stringify({ provider_event_id: `auth-${crypto.randomUUID()}`, merchant: form.get('merchant'), amount_cents: positiveCents(form.get('auth_amount')) }) }); })}><b>Simulate card authorization</b><div className="simulator-fields"><select name="card_id" aria-label="Choose card">{cards.filter((card) => card.status === 'active').map((card) => <option key={card.id} value={card.id}>•••• {card.last4}</option>)}</select><input name="merchant" required placeholder="Merchant name"/><input name="auth_amount" required inputMode="numeric" placeholder="Amount in cents"/><button className="secondary" disabled={busy || cards.every((card) => card.status !== 'active')}>Authorize</button></div><small>Internal assessment simulator; no real card network is connected.</small></form>}{cardTransactions.length > 0 && <div className="table-wrap"><table><thead><tr><th>Merchant</th><th>Status</th><th>Hold</th><th className="right">Settled</th><th>Event</th></tr></thead><tbody>{cardTransactions.map((ct) => <tr key={ct.id}><td>{ct.merchant}</td><td><span className={`status ${ct.status}`}>{ct.status}</span></td><td>{money(ct.active_hold_cents)}</td><td className="right">{money(ct.settled_amount_cents)}</td><td>{ct.status === 'authorized' && <button className="text-button" onClick={() => cardEvent(ct,'settle')}>Settle</button>}{ct.status === 'settled' && <button className="text-button" onClick={() => cardEvent(ct,'reverse')}>Reverse</button>}</td></tr>)}</tbody></table></div>}</section>
    <section id="payments" className="panel"><div className="panel-heading"><div><h2>Payments</h2><p>Track every transfer in the internal provider simulator.</p></div><span className="count">{payments.length}</span></div>{payments.length ? <div className="table-wrap"><table><thead><tr><th>Recipient</th><th>Reference</th><th>Status</th><th className="right">Amount</th><th>Simulator event</th></tr></thead><tbody>{payments.map((p) => <tr key={p.id}><td><b>{p.recipient_name}</b><small>{p.recipient_account_mask}</small></td><td className="mono">{p.reference}</td><td><span className={`status ${p.status}`}>{p.status}</span></td><td className="right">{money(p.amount_cents, p.currency)}</td><td>{p.status === 'pending' && <button className="text-button" disabled={busy} onClick={() => setPaymentStatus(p,'complete')}>Complete</button>}{p.status === 'completed' && <button className="text-button" disabled={busy} onClick={() => setPaymentStatus(p,'return')}>Record return</button>}</td></tr>)}</tbody></table></div> : <Empty title="No payments yet" text="New payments will appear here with a trackable status." />}</section><IntegrationsPanel accountID={accountID} request={request} onRefresh={() => refresh()} /></div><footer>Ledgerly is an engineering simulation, not a bank. Balances are derived from posted ledger entries.</footer></section>{(detail || showStatement) && <div className="modal-backdrop" role="presentation" onClick={() => { setDetail(null); setShowStatement(false); }}><section className="panel modal" role="dialog" aria-modal="true" aria-labelledby="modal-title" onClick={(event) => event.stopPropagation()}><div className="panel-heading"><div><p className="eyebrow">{detail ? 'Transaction details' : 'Account statement'}</p><h2 id="modal-title">{detail ? detail.description : 'Recent posted activity'}</h2></div><button className="text-button" aria-label="Close" onClick={() => { setDetail(null); setShowStatement(false); }}>Close</button></div>{detail ? <dl className="detail-list"><dt>Amount</dt><dd>{detail.direction === 'debit' ? '−' : '+'}{money(detail.amount_cents, detail.currency)}</dd><dt>Reference</dt><dd className="mono">{detail.reference}</dd><dt>Type</dt><dd>{detail.transaction_type.replaceAll('_', ' ')}</dd><dt>Posted</dt><dd>{date(detail.created_at)}</dd><dt>Direction</dt><dd>{detail.direction}</dd></dl> : <><p className="muted statement-balance">Current ledger balance: {balance ? money(balance.ledger_balance_cents, balance.currency) : '—'} · Available: {balance ? money(balance.available_balance_cents, balance.currency) : '—'}</p><div className="table-wrap"><table><thead><tr><th>Date</th><th>Details</th><th>Reference</th><th className="right">Amount</th></tr></thead><tbody>{transactions.map((t) => <tr key={t.id}><td>{date(t.created_at)}</td><td>{t.description}</td><td className="mono">{t.reference}</td><td className="right">{t.direction === 'debit' ? '−' : '+'}{money(t.amount_cents, t.currency)}</td></tr>)}</tbody></table></div><button className="primary statement-download" onClick={downloadStatement}>Download CSV statement</button></>}</section></div>}</main>;
}

function Header({ name, onLogout, links = [] }: { name: string; onLogout: () => void; links?: { label: string; href: string }[] }) { return <header className="topbar"><Link className="brand" href="/"><span className="brand-mark">L</span><span>Ledgerly</span></Link><nav className="main-nav" aria-label="Main navigation">{links.map((link) => <a key={link.href} href={link.href}>{link.label}</a>)}</nav><div className="topbar-right"><span className="environment"><i />Sandbox workspace</span><span className="account-label">{name}</span><button className="text-button" onClick={onLogout}>Sign out</button></div></header>; }
function logout(setToken: (value: string) => void) { window.localStorage.removeItem('ledgerly-token'); window.localStorage.removeItem('ledgerly-role'); setToken(''); }
function Empty({ title, text }: { title: string; text: string }) { return <div className="empty"><span>↗</span><b>{title}</b><p>{text}</p></div>; }
const ownerLinks = [
  { label: 'Overview', href: '/business/overview' }, { label: 'Account', href: '/business/account' }, { label: 'Activity', href: '/business/transactions' },
  { label: 'Cards', href: '/business/cards' }, { label: 'Payments', href: '/business/payments' },
  { label: 'Statement', href: '/business/statement' }, { label: 'Connections', href: '/business/connections' },
];
const opsLinks = [
  { label: 'Overview', href: '/operations/overview' }, { label: 'Businesses', href: '/operations/businesses' }, { label: 'Accounts', href: '/operations/accounts' },
  { label: 'Transactions', href: '/operations/transactions' }, { label: 'Cards', href: '/operations/cards' },
  { label: 'Payments', href: '/operations/payments' }, { label: 'Reconciliation', href: '/operations/reconciliation' },
  { label: 'Webhooks', href: '/operations/webhooks' }, { label: 'External records', href: '/operations/external-records' },
  { label: 'Investigations', href: '/operations/investigations' }, { label: 'Audit', href: '/operations/audit' },
];
function businessTarget(path: string) {
  if (path === '/business/activity' || path === '/business/transactions' || path.startsWith('/business/transactions/')) return 'activity';
  if (path === '/business/cards') return 'cards';
  if (path === '/business/payments') return 'payments';
  if (path === '/business/connections') return 'connections';
  return path.startsWith('/business/') ? 'overview' : '';
}
function businessPageTitle(path: string) {
  const titles: Record<string, string> = { '/business/overview': 'Business overview', '/business/account': 'Account details', '/business/activity': 'Transaction history', '/business/transactions': 'Transaction history', '/business/cards': 'Card management', '/business/payments': 'Payments', '/business/statement': 'Account statement', '/business/connections': 'Sandbox connections' };
  if (path.startsWith('/business/transactions/')) return 'Transaction details';
  return titles[path] || 'Business overview';
}
function opsTab(path: string) {
  const tabs: Record<string, string> = { '/operations/accounts': 'Accounts', '/operations/businesses': 'Accounts', '/operations/transactions': 'Transactions', '/operations/cards': 'Cards', '/operations/payments': 'Payments', '/operations/reconciliation': 'Reconciliation', '/operations/investigations': 'Reconciliation', '/operations/webhooks': 'Webhooks', '/operations/external-records': 'External records', '/operations/audit': 'Audit' };
  return tabs[path] || 'Accounts';
}
function opsPageTitle(path: string) {
  const titles: Record<string, string> = { '/operations/businesses': 'Businesses', '/operations/accounts': 'Business accounts', '/operations/transactions': 'All transactions', '/operations/cards': 'Card events', '/operations/payments': 'Payment monitoring', '/operations/reconciliation': 'Reconciliation', '/operations/investigations': 'Investigation queue', '/operations/webhooks': 'Webhook events', '/operations/external-records': 'External bank transactions', '/operations/audit': 'Audit log' };
  return titles[path] || 'Review the full ledger';
}
function OpsDashboard({ data, request, refresh, initialTab }: { data: Record<string, unknown>; request: (path: string, options?: RequestInit) => Promise<Record<string, unknown>>; refresh: () => Promise<void>; initialTab: string }) {
  const [tab, setTab] = useState(initialTab);
  const [search, setSearch] = useState('');
  const [page, setPage] = useState(0);
  const tabs = ['Accounts', 'Transactions', 'Cards', 'Payments', 'Reconciliation', 'Webhooks', 'External records', 'Audit'];
  useEffect(() => { setTab(initialTab); setPage(0); }, [initialTab]);
  const overview = data.overview as { businesses?: number; accounts?: number; open_cases?: number; webhook_failures?: number } | undefined;
  const payloadKeys: Record<string, string> = { Accounts:'accts', Transactions:'tx', Cards:'cardRows', Payments:'payRows', Reconciliation:'cases', Webhooks:'webhooks', 'External records':'external', Audit:'audit' };
  const keyName = payloadKeys[tab]; const response = data[keyName] as Record<string, unknown> | undefined; const rows = response ? Object.values(response)[0] as OpsRow[] : [];
  const filteredRows = rows.filter((row) => JSON.stringify(row).toLowerCase().includes(search.trim().toLowerCase()));
  const pageRows = filteredRows.slice(page * 25, (page + 1) * 25);
  const run = async (path:string, body?:unknown) => { await request(path,{method:'POST',body:JSON.stringify(body ?? {})}); await refresh(); };
  return <><div className="balance-grid ops-metrics">{[['Businesses',overview?.businesses],['Accounts',overview?.accounts],['Open cases',overview?.open_cases],['Webhook failures',overview?.webhook_failures]].map(([label,value])=><article className="metric-card" key={String(label)}><span>{label}</span><strong>{value ?? '—'}</strong><small>Current workspace</small></article>)}</div><section id="ops-review" className="panel"><div className="tab-row">{tabs.map((item)=><button key={item} className={tab===item?'active':''} onClick={()=>{setTab(item);setPage(0);}}>{item}</button>)}</div><div className="ops-toolbar"><input aria-label="Search current records" value={search} onChange={(event)=>{setSearch(event.target.value);setPage(0);}} placeholder={`Search ${tab.toLowerCase()}…`} />{tab==='Reconciliation'&&<button className="secondary compact" onClick={()=>run('/api/v1/ops/reconciliation/runs')}>Run reconciliation</button>}</div>{tab==='Reconciliation'&&<div className="reconcile-banner"><div><b>Imported records and posted ledger activity</b><small>Matches amount in cents, currency, and date. Review each generated finding before resolution.</small></div></div>}{pageRows.length ? <><div className="table-wrap"><table><thead><tr>{Object.keys(pageRows[0]).slice(0,7).map((key)=><th key={key}>{key.replaceAll('_',' ')}</th>)}{tab==='Reconciliation'&&<th>Action</th>}</tr></thead><tbody>{pageRows.map((row,index)=><tr key={String(row.id||index)}>{Object.keys(pageRows[0]).slice(0,7).map((key)=><td key={key}>{formatOpsValue(row[key])}</td>)}{tab==='Reconciliation'&&row.status!=='resolved'&&<td><button className="text-button" onClick={async()=>{const text=window.prompt('Resolution notes');if(text)await run(`/api/v1/ops/reconciliation/cases/${String(row.id)}/resolve`,{notes:text});}}>Resolve</button></td>}</tr>)}</tbody></table></div><div className="pagination"><span>{filteredRows.length ? `${page*25+1}–${Math.min((page+1)*25,filteredRows.length)} of ${filteredRows.length}` : 'No records'}</span><button className="secondary compact" disabled={page===0} onClick={()=>setPage(page-1)}>Previous</button><button className="secondary compact" disabled={(page+1)*25>=filteredRows.length} onClick={()=>setPage(page+1)}>Next</button></div></>:<Empty title={tab==='Reconciliation'?'No findings match':'No records match'} text={tab==='Reconciliation'?'Run reconciliation after importing external transactions.':'Try a different search or review another section.'} />}</section><div className="dashboard-grid"><section id="business-list" className="panel"><h2>All businesses</h2>{((data.business as {businesses?:Record<string,unknown>[]}|undefined)?.businesses||[]).map((b)=><div className="business-row" key={String(b.id)}><span className="brand-mark small">{String(b.display_name||'B').slice(0,1)}</span><div><b>{String(b.display_name)}</b><small>{String(b.legal_name)} · {String(b.accounts)} account(s)</small></div><span className="pill">{String(b.status)}</span></div>)}</section><section id="investigations" className="panel"><h2>Open investigations</h2><p className="muted">Resolve findings with a note to add a traceable audit entry.</p>{(data.cases as {cases?:Record<string,unknown>[]}|undefined)?.cases?.filter((c)=>c.status!=='resolved').slice(0,5).map((c)=><div className="business-row" key={String(c.id)}><span className="status open">{String(c.discrepancy_type).replaceAll('_',' ')}</span><div><b>{String(c.business_name||'Unassigned account')}</b><small>{String(c.summary)}</small></div><button className="text-button" onClick={async()=>{const text=window.prompt('Resolution notes');if(text)await run(`/api/v1/ops/reconciliation/cases/${String(c.id)}/resolve`,{notes:text});}}>Resolve</button></div>)}</section></div></>;
}
function formatOpsValue(value: unknown) { if (value === null || value === undefined) return '—'; if (typeof value === 'object') return JSON.stringify(value); return String(value); }
