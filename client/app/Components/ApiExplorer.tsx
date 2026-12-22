'use client';

import { useState } from 'react';
import { tracedFetch } from '../telemetry';

type Method = 'GET' | 'POST' | 'PATCH' | 'DELETE';
type Preset = { label: string; method: Method; path: string; body?: string };

function presets(userId: string): Preset[] {
  const example = { user_id:userId, description:'API explorer example', payee:'Demo', amount:'-12.50', currency:'USD', category:'Shopping', transaction_date:new Date().toLocaleDateString('en-CA') };
  return [
    { label:'Gateway health', method:'GET', path:'/../healthz' },
    { label:'List users', method:'GET', path:'/users' },
    { label:'List transactions', method:'GET', path:`/transactions?user_id=${encodeURIComponent(userId)}` },
    { label:'Create transaction', method:'POST', path:'/transactions', body:JSON.stringify(example, null, 2) },
    { label:'Invalid transaction (400)', method:'POST', path:'/transactions', body:JSON.stringify({ ...example, amount:'0' }, null, 2) },
    { label:'Unknown transaction (404)', method:'GET', path:'/transactions/00000000-0000-0000-0000-000000000000' },
    { label:'Update transaction', method:'PATCH', path:'/transactions/REPLACE_WITH_ID', body:JSON.stringify(example, null, 2) },
    { label:'Delete transaction', method:'DELETE', path:'/transactions/REPLACE_WITH_ID' },
  ];
}

export default function ApiExplorer({ userId }: { userId: string }) {
  const [method,setMethod] = useState<Method>('GET');
  const [path,setPath] = useState('/../healthz');
  const [body,setBody] = useState('');
  const [preset,setPreset] = useState('0');
  const [result,setResult] = useState('Choose a request and select Send request.');
  const [running,setRunning] = useState(false);
  const entries = presets(userId);

  async function send(event: React.FormEvent) {
    event.preventDefault();
    if (!path.startsWith('/') || path.startsWith('//')) { setResult('Enter a gateway-relative path starting with /.'); return; }
    setRunning(true);
    setResult('Sending request…');
    try {
      const response = await tracedFetch(path, { method, headers: { 'X-Demo-User-ID': userId }, body: method === 'POST' || method === 'PATCH' ? body || undefined : undefined }, `ui.api_explorer.${method.toLowerCase()}`);
      const raw = await response.text();
      let formatted = raw || '(empty response)';
      try { formatted = JSON.stringify(JSON.parse(raw), null, 2); } catch { /* Preserve non-JSON responses. */ }
      setResult(`HTTP ${response.status} ${response.statusText}\n\n${formatted}`);
    } catch (error) { setResult(`Request failed\n\n${error instanceof Error ? error.message : String(error)}`); }
    finally { setRunning(false); }
  }

  return <section className="api-explorer" aria-labelledby="explorer-title">
    <div><h2 id="explorer-title">Gateway API explorer</h2><p>Send traced requests to the local API. Create, update, and delete requests change real demo data.</p></div>
    <form onSubmit={send}>
      <label>Request preset<select value={preset} onChange={e=>{ const next=entries[Number(e.target.value)]; setPreset(e.target.value); setMethod(next.method); setPath(next.path); setBody(next.body || ''); }}>{entries.map((entry,i)=><option key={entry.label} value={i}>{entry.method} · {entry.label}</option>)}</select></label>
      <div className="explorer-request"><label>Method<select value={method} onChange={e=>setMethod(e.target.value as Method)}>{['GET','POST','PATCH','DELETE'].map(m=><option key={m}>{m}</option>)}</select></label><label>Gateway path<input value={path} onChange={e=>setPath(e.target.value)} required spellCheck={false}/></label></div>
      {(method === 'POST' || method === 'PATCH') && <label>Request body<textarea value={body} onChange={e=>setBody(e.target.value)} rows={9} spellCheck={false}/></label>}
      <button className="button" type="submit" disabled={running}>{running ? 'Sending…' : 'Send request'}</button>
    </form>
    <div><h3>Response</h3><pre className="explorer-response" aria-live="polite">{result}</pre></div>
  </section>;
}
