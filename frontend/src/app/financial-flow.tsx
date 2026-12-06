'use client';

import { money, Notice, shortDate, StateBadge, StatCards, useApiObject, APIRequest } from './components';

export type FlowNode = {
  id: string;
  kind: string;
  label: string;
  sublabel?: string;
  amount_cents?: number;
  currency?: string;
  direction?: string;
  symbol: string;
  tone: string;
  status?: string;
  reference?: string;
  entity_type?: string;
  entity_id?: string;
  timestamp?: string;
  counterparty?: string;
};

export type FlowEdge = {
  id: string;
  from: string;
  to: string;
  kind: string;
  label: string;
  amount_cents?: number;
  currency?: string;
  direction?: string;
  symbol: string;
  tone: string;
};

export type FlowTotals = {
  incoming_cents: number;
  outgoing_cents: number;
  settled_cents: number;
  returned_out_cents: number;
  returned_in_cents: number;
  fee_cents: number;
  tax_cents: number;
  unsettled_cents: number;
  pending_cents: number;
};

export type FlowGraph = {
  root_id: string;
  title: string;
  scope: string;
  nodes: FlowNode[];
  edges: FlowEdge[];
  totals: FlowTotals;
  notice: string;
  generated_at: string;
};

const humanize = (value: string) => value.replaceAll('_', ' ');

export function FinancialFlow({ graph, loading, error }: { graph: FlowGraph | null; loading?: boolean; error?: string }) {
  if (loading && !graph) return <p className="muted">Loading financial flow…</p>;
  if (error) return <Notice message={error} error />;
  if (!graph) return null;
  const totals = graph.totals;
  const label = (id: string) => graph.nodes.find((node) => node.id === id)?.label || id;
  const flowCards = [
    { label: 'Incoming', value: money(totals.incoming_cents, 'USD'), note: 'Completed credits into scope', primary: true },
    { label: 'Outgoing', value: money(totals.outgoing_cents, 'USD'), note: 'Completed debits from scope' },
    { label: 'Settled', value: money(totals.settled_cents, 'USD'), note: 'Receiver-allocated settlements' },
    { label: 'Returned to sender', value: money(totals.returned_out_cents, 'USD'), note: 'Compensating returns' },
    { label: 'Unsettled', value: money(totals.unsettled_cents, 'USD'), note: 'Eligible remainder not yet settled' },
    { label: 'Pending', value: money(totals.pending_cents, 'USD'), note: 'In-flight payments' },
    ...(totals.fee_cents > 0 || totals.tax_cents > 0 ? [
      { label: 'Fees recorded', value: money(totals.fee_cents, 'USD'), note: 'Fee components in scope' },
      { label: 'Tax recorded', value: money(totals.tax_cents, 'USD'), note: 'Tax components in scope' },
    ] : []),
  ];
  return <>
    <Notice message={graph.notice} />
    <StatCards items={flowCards} />
    <section className="panel">
      <div className="panel-heading"><div><h2>{graph.title || 'Financial flow'}</h2><p>{humanize(graph.scope)} · generated {shortDate(graph.generated_at)}</p></div></div>
      {!graph.nodes.length ? <p className="muted">No linked records in this scope yet.</p> : <div className="flow-board">
        {graph.nodes.map((node) => <article key={node.id} className={`flow-node tone-${node.tone}${node.id === graph.root_id ? ' root' : ''}`}>
          <span className="flow-symbol" aria-hidden>{node.symbol}</span>
          <div className="flow-node-body">
            <b>{node.label}</b>
            {node.sublabel && <small>{node.sublabel}</small>}
            <div className="flow-meta">
              {Boolean(node.amount_cents) && <span className={`amount ${node.direction === 'in' ? 'credit' : node.direction === 'out' ? 'debit' : ''}`}>{node.direction === 'in' ? '+' : node.direction === 'out' ? '−' : ''}{money(Number(node.amount_cents), node.currency || 'USD')}</span>}
              {node.status && <StateBadge value={node.status} />}
              {node.timestamp && <small>{shortDate(node.timestamp)}</small>}
            </div>
            {node.reference && <small className="mono">{node.reference}</small>}
          </div>
        </article>)}
      </div>}
      {graph.edges.length > 0 && <div className="table-wrap flow-edges"><table><thead><tr><th>Connection</th><th>From</th><th>To</th><th>Kind</th><th className="right">Amount</th></tr></thead><tbody>
        {graph.edges.map((edge) => <tr key={edge.id}>
          <td><b>{edge.symbol} {edge.label}</b></td>
          <td>{label(edge.from)}</td>
          <td>{label(edge.to)}</td>
          <td>{humanize(edge.kind)}</td>
          <td className="right">{edge.amount_cents ? <span className={`amount ${edge.direction === 'in' ? 'credit' : edge.direction === 'out' ? 'debit' : ''}`}>{money(Number(edge.amount_cents), edge.currency || 'USD')}</span> : '—'}</td>
        </tr>)}
      </tbody></table></div>}
    </section>
  </>;
}

// FlowSection fetches a flow endpoint and renders it inside a panel.
export function FlowSection({ request, path, title = 'Financial flow', description = 'Read-only visualization of linked payments, settlements, returns and journals.' }: { request: APIRequest; path: string; title?: string; description?: string }) {
  const flow = useApiObject<FlowGraph>(request, path);
  return <section className="panel">
    <div className="panel-heading"><div><h2>{title}</h2><p>{description}</p></div></div>
    <FinancialFlow graph={flow.data} loading={flow.loading} error={flow.error} />
  </section>;
}
