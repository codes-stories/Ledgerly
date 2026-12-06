'use client';

import Image from 'next/image';
import Link from 'next/link';
import { usePathname } from 'next/navigation';
import { ReactNode, useCallback, useEffect, useState } from 'react';

export type APIRequest = (path: string, options?: RequestInit) => Promise<Record<string, unknown>>;
export type Account = { id: string; business_id: string; account_number: string; currency: string; status: string };
export type JsonRow = Record<string, unknown>;

export function useApiRows(request: APIRequest, path: string, key: string) {
  const [rows, setRows] = useState<JsonRow[]>([]);
  const [loading, setLoading] = useState(Boolean(path));
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);
  const reload = useCallback(() => setRevision((current) => current + 1), []);
  useEffect(() => {
    if (!path) { setRows([]); setLoading(false); return; }
    let active = true;
    setLoading(true);
    setError('');
    request(path).then((body) => {
      if (active) setRows(Array.isArray(body[key]) ? body[key] as JsonRow[] : []);
    }).catch((cause: Error) => { if (active) setError(cause.message); })
      .finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [request, path, key, revision]);
  return { rows, loading, error, reload };
}

export function useApiObject<T extends Record<string, unknown>>(request: APIRequest, path: string) {
  const [data, setData] = useState<T | null>(null);
  const [loading, setLoading] = useState(Boolean(path));
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);
  const reload = useCallback(() => setRevision((current) => current + 1), []);
  useEffect(() => {
    if (!path) { setData(null); setLoading(false); return; }
    let active = true;
    setLoading(true);
    setError('');
    request(path).then((body) => { if (active) setData(body as T); })
      .catch((cause: Error) => { if (active) setError(cause.message); })
      .finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [request, path, revision]);
  return { data, loading, error, reload };
}

export const money = (cents: number, currency = 'USD') => new Intl.NumberFormat('en-US', { style: 'currency', currency }).format(cents / 100);
export const shortDate = (value: unknown) => {
  if (!value) return '—';
  const date = new Date(String(value));
  return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleString('en-US', { month: 'short', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit' });
};
export const dollarsToCents = (value: string) => {
  const match = /^(\d+)(?:\.(\d{1,2}))?$/.exec(value.trim());
  if (!match) throw new Error('Enter a USD amount with up to two decimal places.');
  const cents = Number.parseInt(match[1], 10) * 100 + Number.parseInt((match[2] || '').padEnd(2, '0') || '0', 10);
  if (!Number.isSafeInteger(cents) || cents <= 0) throw new Error('Amount must be positive and within the supported range.');
  return cents;
};

export function WorkspaceFrame({ role, title, children, onLogout }: { role: 'owner' | 'ops'; title: string; children: ReactNode; onLogout: () => void }) {
  const pathname = usePathname() || '';
  const links = role === 'owner' ? [
    ['Overview', '/business/overview'], ['Account', '/business/account'], ['Activity', '/business/transactions'], ['Cards', '/business/cards'], ['Payments', '/business/payments'], ['Received', '/business/received'], ['Flow', '/business/flow'], ['Statement', '/business/statement'], ['Connections', '/business/connections'],
  ] : [
    ['Overview', '/operations/overview'], ['Users', '/operations/users'], ['Businesses', '/operations/businesses'], ['Accounts', '/operations/accounts'], ['Transactions', '/operations/transactions'], ['Cards', '/operations/cards'], ['Payments', '/operations/payments'], ['Reconciliation', '/operations/reconciliation'], ['Investigations', '/operations/investigations'], ['Webhooks', '/operations/webhooks'], ['External records', '/operations/external-records'], ['Audit', '/operations/audit'],
  ];
  return <main className="app-shell"><header className="topbar"><Link className="brand" href={role === 'owner' ? '/business/overview' : '/operations/overview'}><Image className="brand-logo" src="/ledgerly-logo.png" alt="Ledgerly" width={1499} height={428} priority /></Link><nav className="main-nav" aria-label={`${role} navigation`}>{links.map(([label, href]) => {
    const active = pathname === href || (pathname.startsWith(`${href}/`) && href !== '/business/overview' && href !== '/operations/overview');
    return <Link key={href} href={href} className={active ? 'active' : undefined} aria-current={active ? 'page' : undefined}>{label}</Link>;
  })}</nav><div className="topbar-right"><span className="environment"><i />Sandbox workspace</span><span className="account-label">{title}</span><button className="text-button" onClick={onLogout}>Sign out</button></div></header><section className="content">{children}<footer>Ledgerly is a financial operations simulation, not a bank.</footer></section></main>;
}

export function PageHeading({ eyebrow, title, description, action }: { eyebrow: string; title: string; description: string; action?: ReactNode }) {
  return <div className="page-heading"><div><p className="eyebrow">{eyebrow}</p><h1>{title}</h1><p className="muted">{description}</p></div>{action && <div className="heading-actions">{action}</div>}</div>;
}

export function Panel({ title, description, count, action, children }: { title: string; description?: string; count?: number; action?: ReactNode; children: ReactNode }) {
  return <section className="panel"><div className="panel-heading"><div><h2>{title}</h2>{description && <p>{description}</p>}</div>{action || (count !== undefined ? <span className="count">{count}</span> : null)}</div>{children}</section>;
}

export function StatCards({ items }: { items: { label: string; value: string; note?: string; primary?: boolean }[] }) {
  return <section className="balance-grid">{items.map((item) => <article className={item.primary ? 'balance-card' : 'metric-card'} key={item.label}><span>{item.label}</span><strong>{item.value}</strong>{item.note && <small>{item.note}</small>}</article>)}</section>;
}

export function StateBadge({ value }: { value: unknown }) {
  const state = String(value || 'unknown').toLowerCase().replaceAll(' ', '_');
  return <span className={`status ${state}`}>{String(value || 'unknown').replaceAll('_', ' ')}</span>;
}

export function EmptyState({ title, detail, action }: { title: string; detail: string; action?: ReactNode }) {
  return <div className="empty"><span>↗</span><b>{title}</b><p>{detail}</p>{action}</div>;
}

export function DataTable({ columns, rows, rowKey = 'id', emptyTitle = 'Nothing here yet', emptyDetail = 'Records will appear here when available.' }: { columns: { key: string; label: string; render?: (row: JsonRow) => ReactNode }[]; rows: JsonRow[]; rowKey?: string; emptyTitle?: string; emptyDetail?: string }) {
  if (!rows.length) return <EmptyState title={emptyTitle} detail={emptyDetail} />;
  return <div className="table-wrap"><table><thead><tr>{columns.map((column) => <th key={column.key}>{column.label}</th>)}</tr></thead><tbody>{rows.map((row, index) => <tr key={String(row[rowKey] ?? index)}>{columns.map((column) => <td key={column.key}>{column.render ? column.render(row) : formatCell(row[column.key])}</td>)}</tr>)}</tbody></table></div>;
}

function formatCell(value: unknown) {
  if (value === null || value === undefined || value === '') return '—';
  if (typeof value === 'boolean') return value ? 'Yes' : 'No';
  if (typeof value === 'object') return JSON.stringify(value);
  return String(value);
}

export function Notice({ message, error = false }: { message: string; error?: boolean }) {
  if (!message) return null;
  return <p className={`notice${error ? ' error' : ''}`} role={error ? 'alert' : 'status'}>{message}</p>;
}
