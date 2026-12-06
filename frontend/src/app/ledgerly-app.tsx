'use client';

import Image from 'next/image';
import { FormEvent, useCallback, useEffect, useState } from 'react';
import { usePathname } from 'next/navigation';
import { APIRequest, Notice } from './components';
import OwnerPages from './owner-pages';
import OperationsPages from './operations-pages';

const API = process.env.NEXT_PUBLIC_API_URL || 'http://localhost:8080';
type Role = 'owner' | 'ops';

export default function LedgerlyApp() {
  const pathname = usePathname();
  const [token, setToken] = useState('');
  const [role, setRole] = useState<Role>('owner');
  const [path, setPath] = useState('/login');
  const [ready, setReady] = useState(false);
  const [mode, setMode] = useState<'login' | 'register'>('login');
  const [loginRole, setLoginRole] = useState<Role>('owner');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const request = useCallback<APIRequest>(async (endpoint, options = {}) => {
    const response = await fetch(`${API}${endpoint}`, {
      ...options,
      headers: {
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
        ...(options.body ? { 'Content-Type': 'application/json' } : {}),
        ...options.headers,
      },
    });
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(typeof body.error === 'string' ? body.error : `Request failed (${response.status})`);
    return body;
  }, [token]);

  useEffect(() => {
    const currentPath = window.location.pathname;
    const savedToken = window.localStorage.getItem('ledgerly-token') || '';
    const savedRole = (window.localStorage.getItem('ledgerly-role') || (currentPath.startsWith('/operations') ? 'ops' : 'owner')) as Role;
    setToken(savedToken);
    setRole(savedRole);
    setLoginRole(currentPath.startsWith('/operations') ? 'ops' : 'owner');
    setPath(currentPath);
    if (currentPath === '/register') setMode('register');
    setReady(true);
  }, []);
  useEffect(() => { if (pathname) setPath(pathname); }, [pathname]);

  const authenticate = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setBusy(true);
    setError('');
    const data = new FormData(event.currentTarget);
    const payload: Record<string, string> = { email: String(data.get('email')), password: String(data.get('password')) };
    let endpoint = loginRole === 'ops' ? '/api/v1/auth/ops-login' : '/api/v1/auth/login';
    if (mode === 'register' && loginRole === 'owner') {
      endpoint = '/api/v1/auth/register';
      payload.full_name = String(data.get('full_name'));
      payload.business_name = String(data.get('business_name'));
    }
    try {
      const response = await fetch(`${API}${endpoint}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload) });
      const result = await response.json();
      if (!response.ok) throw new Error(result.error || 'Could not sign in.');
      const nextRole = result.role as Role;
      const homePath = nextRole === 'ops' ? '/operations/overview' : '/business/overview';
      window.localStorage.setItem('ledgerly-token', result.access_token);
      window.localStorage.setItem('ledgerly-role', nextRole);
      window.history.replaceState({}, '', homePath);
      setToken(result.access_token);
      setRole(nextRole);
      setPath(homePath);
    } catch (cause) {
      setError((cause as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const logout = () => {
    window.localStorage.removeItem('ledgerly-token');
    window.localStorage.removeItem('ledgerly-role');
    window.history.replaceState({}, '', '/login');
    setToken('');
    setPath('/login');
    setLoginRole('owner');
    setMode('login');
  };

  if (!ready) return <main className="auth-shell"><p className="muted">Loading your Ledgerly workspace…</p></main>;
  if (!token) return <main className="auth-shell"><header className="brand"><Image className="brand-logo auth-logo" src="/ledgerly-logo.png" alt="Ledgerly" width={1499} height={428} priority /><span className="tagline">Every dollar, accounted for.</span></header><section className="auth-card"><p className="eyebrow">Business finance workspace</p><h1>{mode === 'register' ? 'Create your business account' : loginRole === 'ops' ? 'Operations sign in' : 'Welcome back'}</h1><p className="muted">See balances, account activity, and operational reviews in one secure workspace.</p><div className="segmented"><button className={loginRole === 'owner' ? 'selected' : ''} onClick={() => { setLoginRole('owner'); setMode('login'); }}>Business owner</button><button className={loginRole === 'ops' ? 'selected' : ''} onClick={() => { setLoginRole('ops'); setMode('login'); }}>Operations</button></div><form onSubmit={authenticate} className="form-stack">{mode === 'register' && loginRole === 'owner' && <><label>Full name<input name="full_name" autoComplete="name" required /></label><label>Business name<input name="business_name" required /></label></>}<label>Email<input name="email" type="email" autoComplete="email" required /></label><label>Password<input name="password" type="password" autoComplete={mode === 'register' ? 'new-password' : 'current-password'} minLength={mode === 'register' ? 12 : undefined} required /></label><button className="primary" disabled={busy}>{busy ? 'Please wait…' : mode === 'register' ? 'Create business account' : loginRole === 'ops' ? 'Sign in to operations' : 'Sign in'}</button></form>{loginRole === 'owner' && <button className="text-button" onClick={() => setMode(mode === 'login' ? 'register' : 'login')}>{mode === 'login' ? 'Create a business account' : 'I already have an account'}</button>}<Notice message={error} error /><p className="footnote">Fictional customer data · USD · Sandbox environment only</p></section></main>;

  if (role === 'ops') return <OperationsPages path={path} request={request} onLogout={logout} />;
  return <OwnerPages path={path} request={request} onLogout={logout} />;
}
