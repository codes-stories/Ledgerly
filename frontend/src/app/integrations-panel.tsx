'use client';

import { FormEvent, useCallback, useEffect, useState } from 'react';
import { usePlaidLink } from 'react-plaid-link';
import { Elements, PaymentElement, useElements, useStripe } from '@stripe/react-stripe-js';
import { loadStripe } from '@stripe/stripe-js';

type API = (path: string, options?: RequestInit) => Promise<Record<string, unknown>>;
type Readiness = { stripe: { secret_key: boolean; webhook_secret: boolean }; plaid: { client_id: boolean; secret: boolean; encryption_key: boolean } };
type BankItem = { id: string; plaid_item_id: string; status: string; accounts: { id: string; name: string; official_name?: string; mask?: string; type: string; subtype?: string; currency: string }[] };
type ExternalTransaction = { id: string; amount_cents: number; currency: string; name: string; merchant_name?: string; transaction_date: string; status: string; external_account_name: string; external_account_mask?: string };

const stripeKey = process.env.NEXT_PUBLIC_STRIPE_PUBLISHABLE_KEY || '';
const stripeTestKey = stripeKey.startsWith('pk_test_') ? stripeKey : '';
const stripePromise = stripeTestKey ? loadStripe(stripeTestKey) : null;
const money = (cents: number, currency: string) => new Intl.NumberFormat('en-US', { style: 'currency', currency }).format(cents / 100);
const toCents = (value: string) => {
  const match = /^(\d+)(?:\.(\d{1,2}))?$/.exec(value.trim());
  if (!match) throw new Error('Enter an amount with up to two decimal places.');
  const cents = Number.parseInt(match[1], 10) * 100 + Number.parseInt((match[2] || '').padEnd(2, '0') || '0', 10);
  if (!Number.isSafeInteger(cents) || cents < 50 || cents > 99_999_999) throw new Error('Funding must be between $0.50 and $999,999.99.');
  return cents;
};

export default function IntegrationsPanel({ accountID, request, onRefresh }: { accountID: string; request: API; onRefresh: () => Promise<void> }) {
  const [clientSecret, setClientSecret] = useState('');
  const [fundingAmount, setFundingAmount] = useState('');
  const [items, setItems] = useState<BankItem[]>([]);
  const [external, setExternal] = useState<ExternalTransaction[]>([]);
  const [status, setStatus] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [readiness, setReadiness] = useState<Readiness | null>(null);

  const loadPlaidItems = useCallback(async () => {
    const [itemResponse, transactionResponse] = await Promise.all([
      request(`/api/v1/accounts/${accountID}/plaid/items`),
      request(`/api/v1/accounts/${accountID}/plaid/transactions`),
    ]);
    setItems((itemResponse.items || []) as BankItem[]);
    setExternal((transactionResponse.transactions || []) as ExternalTransaction[]);
  }, [accountID, request]);
  useEffect(() => { if (accountID) loadPlaidItems().catch((cause: Error) => setError(cause.message)); }, [accountID, loadPlaidItems]);
  useEffect(() => {
    if (!accountID) return;
    request('/api/v1/integrations/status')
      .then((result) => setReadiness(result as unknown as Readiness))
      .catch((cause: Error) => setError(cause.message));
  }, [accountID, request]);

  const createIntent = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault(); setBusy(true); setError(''); setStatus('');
    try {
      const amount = toCents(fundingAmount);
      const result = await request(`/api/v1/accounts/${accountID}/funding/stripe/payment-intents`, {
        method: 'POST', headers: { 'Idempotency-Key': `stripe-${crypto.randomUUID()}` }, body: JSON.stringify({ amount_cents: amount }),
      });
      setClientSecret(String(result.client_secret || ''));
      if (!result.client_secret) throw new Error('Stripe did not return a client secret.');
    } catch (cause) { setError((cause as Error).message); }
    finally { setBusy(false); }
  };

  const startPlaid = async () => {
    setBusy(true); setError(''); setStatus('');
    try {
      const result = await request(`/api/v1/accounts/${accountID}/plaid/link-token`, { method: 'POST', body: '{}' });
      setLinkToken(String(result.link_token || ''));
    } catch (cause) { setError((cause as Error).message); }
    finally { setBusy(false); }
  };
  const [linkToken, setLinkToken] = useState('');

  const onPlaidSuccess = async (publicToken: string) => {
    setBusy(true); setError(''); setStatus('');
    try {
      const result = await request(`/api/v1/accounts/${accountID}/plaid/exchange`, { method: 'POST', body: JSON.stringify({ public_token: publicToken }) });
      const plaidItemID = String(result.plaid_item_id || '');
      if (!plaidItemID) throw new Error('Plaid exchange did not return the linked item.');
      const synced = await request(`/api/v1/accounts/${accountID}/plaid/items/${encodeURIComponent(plaidItemID)}/sync`, { method: 'POST', body: '{}' });
      setStatus(`Bank connected. Imported ${Number(synced.added || 0)} transactions.`);
      setLinkToken(''); await loadPlaidItems(); await onRefresh();
    } catch (cause) { setError((cause as Error).message); }
    finally { setBusy(false); }
  };

  const syncItem = async (item: BankItem) => {
    setBusy(true); setError(''); setStatus('');
    try {
      const result = await request(`/api/v1/accounts/${accountID}/plaid/items/${encodeURIComponent(item.plaid_item_id)}/sync`, { method: 'POST', body: '{}' });
      setStatus(`Sync complete · ${Number(result.added || 0)} added, ${Number(result.modified || 0)} updated, ${Number(result.removed || 0)} removed.`);
      await loadPlaidItems();
    } catch (cause) { setError((cause as Error).message); }
    finally { setBusy(false); }
  };

  return <section id="connections" className="panel integrations-panel">
    <div className="panel-heading"><div><p className="eyebrow">Sandbox connections</p><h2>Bring your financial records together</h2><p>Connect a test payment method or import external bank activity for reconciliation.</p></div><span className="sandbox-label">TEST MODE</span></div>
    {status && <p className="notice" role="status">{status}</p>}{error && <p className="notice error" role="alert">{error}</p>}
    <div className="integration-grid">
      <article className="integration-card stripe-card"><div className="integration-brand"><span className="provider-icon stripe-icon">S</span><div><b>Stripe funding</b><small>Verified test payments</small></div><span className="provider-state">{stripeReady(readiness, stripePromise) ? 'Ready' : 'Setup needed'}</span></div>
        {!stripeReady(readiness, stripePromise) ? <SetupChecklist provider="Stripe" variables={[['STRIPE_SECRET_KEY', Boolean(readiness?.stripe.secret_key)], ['STRIPE_WEBHOOK_SECRET', Boolean(readiness?.stripe.webhook_secret)], ['NEXT_PUBLIC_STRIPE_PUBLISHABLE_KEY', Boolean(stripePromise)]]} detail="Set Stripe test-mode keys in .env. Rebuild the web container after adding the publishable key." /> : !clientSecret ? <form className="integration-form" onSubmit={createIntent}><label>Funding amount<input value={fundingAmount} onChange={(event) => setFundingAmount(event.target.value)} inputMode="decimal" placeholder="500.00" required /></label><button className="primary" disabled={busy || !accountID}>{busy ? 'Preparing secure checkout…' : 'Continue to secure checkout'}</button><p>Funds are added only after Stripe sends a verified success event.</p></form> : <Elements stripe={stripePromise} options={{ clientSecret, appearance: { theme: 'stripe', variables: { colorPrimary: '#174d35', borderRadius: '9px' } } }}><StripePaymentForm onCancel={() => setClientSecret('')} onComplete={async () => { setStatus('Payment submitted. Your ledger updates when the verified Stripe webhook is processed.'); setClientSecret(''); await onRefresh(); }} /></Elements>}
      </article>
      <article className="integration-card plaid-card"><div className="integration-brand"><span className="provider-icon plaid-icon">P</span><div><b>Plaid Sandbox</b><small>External records only</small></div><span className="provider-state">{plaidReady(readiness) ? (items.length ? `${items.length} connected` : 'Ready to connect') : 'Setup needed'}</span></div>
        <p className="integration-copy">Connect a fictional sandbox bank account. Imported records stay separate from your Ledgerly balance.</p>
        {!plaidReady(readiness) ? <SetupChecklist provider="Plaid Sandbox" variables={[["PLAID_CLIENT_ID", Boolean(readiness?.plaid.client_id)], ["PLAID_SECRET", Boolean(readiness?.plaid.secret)], ["PLAID_ENCRYPTION_KEY", Boolean(readiness?.plaid.encryption_key)]]} detail="Add the Sandbox client ID and secret plus a base64-encoded 32-byte encryption key to .env, then restart the API." /> : linkToken ? <PlaidLinkButton linkToken={linkToken} busy={busy} onSuccess={onPlaidSuccess} onExit={() => setLinkToken('')} /> : <button className="secondary" disabled={busy || !accountID} onClick={startPlaid}>{busy ? 'Preparing secure connection…' : 'Connect sandbox bank'}</button>}
        {items.map((item) => <div className="linked-bank" key={item.id}><div><b>{item.accounts.map((bank) => bank.name).join(', ') || 'Connected institution'}</b><small>{item.accounts.map((bank) => bank.mask ? `${bank.name} •••• ${bank.mask}` : bank.name).join(' · ')} · {item.status}</small></div><button className="text-button" disabled={busy || item.status !== 'active'} onClick={() => syncItem(item)}>Sync</button></div>)}
      </article>
    </div>
    {external.length > 0 && <div className="external-preview"><div className="panel-heading"><div><h3>Imported external activity</h3><p>These bank records are not Ledgerly ledger entries.</p></div><button className="text-button" onClick={async () => { await loadPlaidItems(); setStatus('External records refreshed.'); }}>Refresh</button></div><div className="table-wrap"><table><thead><tr><th>External transaction</th><th>Bank account</th><th>Date</th><th>Status</th><th className="right">Amount</th></tr></thead><tbody>{external.slice(0, 5).map((transaction) => <tr key={transaction.id}><td><b>{transaction.merchant_name || transaction.name}</b><small>{transaction.name}</small></td><td>{transaction.external_account_name}{transaction.external_account_mask ? ` •••• ${transaction.external_account_mask}` : ''}</td><td>{transaction.transaction_date}</td><td><span className={`status ${transaction.status}`}>{transaction.status}</span></td><td className="right">{money(transaction.amount_cents, transaction.currency)}</td></tr>)}</tbody></table></div></div>}
  </section>;
}

function stripeReady(readiness: Readiness | null, stripe: typeof stripePromise) {
  return Boolean(readiness?.stripe.secret_key && readiness.stripe.webhook_secret && stripe);
}

function plaidReady(readiness: Readiness | null) {
  return Boolean(readiness?.plaid.client_id && readiness.plaid.secret && readiness.plaid.encryption_key);
}

function SetupChecklist({ provider, variables, detail }: { provider: string; variables: [string, boolean][]; detail: string }) {
  return <div className="setup-checklist"><p>{detail}</p><b>{provider} setup</b><ul>{variables.map(([name, configured]) => <li key={name}><code>{name}</code><span className={configured ? 'configured' : ''}>{configured ? 'Configured' : 'Add to .env'}</span></li>)}</ul></div>;
}

function PlaidLinkButton({ linkToken, busy, onSuccess, onExit }: { linkToken: string; busy: boolean; onSuccess: (token: string) => Promise<void>; onExit: () => void }) {
  const config = { token: linkToken, onSuccess: (publicToken: string | null) => { if (publicToken) void onSuccess(publicToken); }, onExit };
  const { open, ready, error } = usePlaidLink(config);
  return <><button className="secondary" disabled={!ready || busy || Boolean(error)} onClick={() => open()}>{error ? 'Plaid Link unavailable' : 'Open secure Plaid Link'}</button>{error && <small className="inline-error">Could not load Plaid Link. Check the browser connection and try again.</small>}</>;
}

function StripePaymentForm({ onCancel, onComplete }: { onCancel: () => void; onComplete: () => Promise<void> }) {
  const stripe = useStripe(); const elements = useElements(); const [busy, setBusy] = useState(false); const [error, setError] = useState('');
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault(); if (!stripe || !elements) return;
    setBusy(true); setError('');
    const result = await stripe.confirmPayment({ elements, confirmParams: { return_url: window.location.href }, redirect: 'if_required' });
    if (result.error) { setError(result.error.message || 'Payment could not be confirmed.'); setBusy(false); return; }
    await onComplete(); setBusy(false);
  };
  return <form className="stripe-payment-form" onSubmit={submit}><PaymentElement /><div className="integration-actions"><button type="button" className="text-button" onClick={onCancel}>Cancel</button><button className="primary" disabled={!stripe || busy}>{busy ? 'Confirming…' : 'Pay securely'}</button></div>{error && <p className="notice error" role="alert">{error}</p>}</form>;
}
