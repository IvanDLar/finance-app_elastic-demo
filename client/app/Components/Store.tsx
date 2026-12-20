'use client';

import { useEffect, useRef, useState } from 'react';
import { apiFetch, tracedFetch } from '../telemetry';
import { runCheckoutTraffic } from '../checkoutTraffic';

type Product = { id: string; name: string; description: string; price_cents: number; currency: string; kind: string };
type Premium = { active: boolean; expires_at?: string | null; next_billing_at?: string | null; cancelled: boolean; daily_price_cents: number; currency: string };
type Order = { id: string; status: string; currency: string; total_cents: number; created_at: string };
const money = (cents: number, currency = 'USD') => new Intl.NumberFormat('en-US', { style: 'currency', currency }).format(cents / 100);

type CheckoutRehearsalMode = 'stopped' | 'healthy' | 'degrading' | 'severe_degradation';
type CheckoutRehearsalStatus = { mode: CheckoutRehearsalMode; ends_at?: string; failure_bps: number; browser_checkout?: boolean };

function CheckoutRehearsal() {
  const [status, setStatus] = useState<CheckoutRehearsalStatus | null>(null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [startedHere, setStartedHere] = useState(false);
  const trafficEndsAt = status?.browser_checkout && status.mode !== 'stopped' ? status.ends_at : undefined;

  useEffect(() => {
    if (!trafficEndsAt || saving) return;
    const controller = new AbortController();
    const run = () => runCheckoutTraffic(controller.signal, Date.parse(trafficEndsAt));
    if (navigator.locks) {
      void navigator.locks.request('coinleaf-checkout-traffic', { signal: controller.signal }, run).catch(() => {});
    } else if (startedHere) {
      void run();
    }
    return () => controller.abort();
  }, [saving, startedHere, trafficEndsAt]);

  useEffect(() => {
    if (saving) return;
    const abort = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function refresh() {
      try {
        const result = await tracedFetch('/store/checkout/demo', { signal: abort.signal }, 'checkout.rehearsal.status');
        if (result.ok) {
          const data = await result.json() as CheckoutRehearsalStatus;
          if (!abort.signal.aborted) setStatus(data);
        } else if (!abort.signal.aborted && [401, 403, 404].includes(result.status)) {
          setStatus(null);
          return;
        }
      } catch {
        // A temporary connection failure is retried on the next refresh.
      }
      if (!abort.signal.aborted) timer = setTimeout(refresh, 5000);
    }
    void refresh();
    return () => {
      abort.abort();
      clearTimeout(timer);
    };
  }, [saving]);

  async function changeMode(mode: CheckoutRehearsalMode) {
    setSaving(true);
    setError('');
    try {
      setStatus(await apiFetch('/store/checkout/demo', {
        method: 'POST', body: JSON.stringify({ mode }),
      }, 'checkout.rehearsal.change'));
      setStartedHere(mode !== 'stopped');
    } catch {
      setError('Could not change the checkout rehearsal mode. Check the current mode before retrying.');
    } finally {
      setSaving(false);
    }
  }

  if (!status) return null;
  return <section className="store-notice" aria-labelledby="checkout-rehearsal-heading">
    <strong id="checkout-rehearsal-heading">Checkout availability demo</strong>
    <label htmlFor="checkout-rehearsal-mode">Checkout traffic</label>
    <select id="checkout-rehearsal-mode" value={status.mode} disabled={saving}
      onChange={event => void changeMode(event.target.value as CheckoutRehearsalMode)}>
      <option value="stopped">Stopped</option>
      <option value="healthy">Healthy traffic</option>
      <option value="degrading">Gradual degradation</option>
      <option value="severe_degradation">Severe degradation (up to 40%)</option>
    </select>
    <span role="status">{status.mode === 'stopped' ? 'No checkout traffic running.' :
      `Target failure rate ${(status.failure_bps / 100).toFixed(2)}%. Stops at ${new Date(status.ends_at!).toLocaleTimeString()}.`}</span>
    {trafficEndsAt && <span>Keep a Store tab open to send checkout traffic.</span>}
    {error && <span role="alert">{error}</span>}
  </section>;
}

export default function Store({ userId }: { userId: string }) {
  const [products, setProducts] = useState<Product[]>([]);
  const [cart, setCart] = useState<Record<string, number>>({});
  const [premium, setPremium] = useState<Premium | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [order, setOrder] = useState<Order | null>(null);
  const [decline, setDecline] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const idempotency = useRef<string | null>(null);
  const submission = useRef(false);
  const headers = { 'X-Demo-User-ID': userId };

  useEffect(() => {
    let cancelled = false;
    setLoading(true); setError(''); setCart({}); setOrder(null); idempotency.current = null;
    Promise.all([
      apiFetch('/store/products', { headers }, 'store.products.list'),
      apiFetch(`/store/premium?user_id=${encodeURIComponent(userId)}`, { headers }, 'store.premium.get'),
    ]).then(([catalog, status]) => {
      if (!cancelled) { setProducts(catalog.products || []); setPremium(status); }
    }).catch(() => { if (!cancelled) setError('Unable to load the store. Please try again later.'); })
      .finally(() => { if (!cancelled) setLoading(false); });
    return () => { cancelled = true; };
  }, [userId]);

  function setQuantity(id: string, quantity: number) {
    idempotency.current = null;
    setOrder(null);
    setCart(current => ({ ...current, [id]: Math.max(0, Math.min(30, Math.floor(quantity))) }));
  }
  const selected = products.filter(product => (cart[product.id] || 0) > 0);
  const total = selected.reduce((sum, product) => sum + product.price_cents * cart[product.id], 0);

  async function checkout() {
    if (submission.current || !selected.length) return;
    submission.current = true; setBusy(true); setError(''); setOrder(null);
    // Reuse this key when retrying an unchanged cart after an uncertain response.
    const items = selected.map(product => ({ product_id:product.id, quantity:cart[product.id] })).sort((a,b)=>a.product_id.localeCompare(b.product_id));
    const fingerprint = JSON.stringify({ user_id:userId, items, simulate:decline ? 'decline' : 'success' });
    const storageKey = `coinleaf-pending-checkout:${fingerprint}`;
    try {
      const pending = sessionStorage.getItem(storageKey);
      if (pending) idempotency.current = pending;
      idempotency.current ||= crypto.randomUUID();
      sessionStorage.setItem(storageKey, idempotency.current);
    } catch {
      setError('Session storage is unavailable. Enable it to safely retry a simulated payment.');
      submission.current = false; setBusy(false); return;
    }
    try {
      let response = await tracedFetch('/store/checkout', {
        method:'POST', headers,
        body:JSON.stringify({ user_id:userId, items, idempotency_key:idempotency.current, simulate:decline ? 'decline' : 'success' }),
      }, 'store.checkout');
      if (response.status === 202) {
        const accepted = await response.json();
        for (let attempt = 0; attempt < 30 && response.status === 202; attempt++) {
          await new Promise(resolve => setTimeout(resolve, 2000));
          response = await tracedFetch(`/store/checkout/status?user_id=${encodeURIComponent(userId)}&idempotency_key=${encodeURIComponent(idempotency.current!)}&fingerprint=${encodeURIComponent(accepted.fingerprint)}`, { headers }, 'store.checkout.status');
        }
        if (response.status === 202) throw new Error('Payment is still pending. Your cart is unchanged; retry safely to check its result.');
      }
      if (response.status === 402) { idempotency.current = null; sessionStorage.removeItem(storageKey); throw new Error('The mock payment was declined. No money was charged; your cart is unchanged.'); }
      if (response.status === 409) throw new Error('Checkout conflicts with an existing order or active subscription. Check your premium status or change the cart before trying again.');
      if (response.status >= 400 && response.status < 500) throw new Error(`Checkout was rejected (HTTP ${response.status}). Check the cart and try again.`);
      if (!response.ok) throw new Error(`Checkout failed (HTTP ${response.status}). Your cart is unchanged; retry safely.`);
      const data = await response.json();
      if (!data.order || data.order.status !== 'succeeded') throw new Error('The simulated payment was not completed. Your cart is unchanged.');
      setOrder(data.order); setCart({}); idempotency.current = null; sessionStorage.removeItem(storageKey);
      try {
        const status = await apiFetch(`/store/premium?user_id=${encodeURIComponent(userId)}`, { headers }, 'store.premium.get');
        setPremium(status);
      } catch { setPremium(null); }
    } catch (err) { setError(err instanceof Error ? err.message : 'Checkout failed. Your cart is unchanged.'); }
    finally { submission.current = false; setBusy(false); }
  }

  async function cancelPremium() {
    setCancelling(true); setError('');
    try {
      await apiFetch('/store/premium/cancel', { method:'POST', headers, body:JSON.stringify({user_id:userId}) }, 'store.premium.cancel');
      setPremium(await apiFetch(`/store/premium?user_id=${encodeURIComponent(userId)}`, { headers }, 'store.premium.get'));
    } catch { setError('Unable to cancel the mock subscription. Please try again.'); }
    finally { setCancelling(false); }
  }

  return <main className="store-page">
    <header className="store-header"><p className="store-eyebrow">COINLEAF STORE</p><h1>More from your money</h1><p>Choose premium time or add a little extra to your demo.</p></header>
    <div className="store-notice"><strong>Simulated checkout</strong><span>Payments use a mock Stripe provider. No card details are collected and no money is charged.</span></div>
    {process.env.NEXT_PUBLIC_COGNITO_ENABLED === 'true' && <CheckoutRehearsal />}
    {loading ? <p>Loading store…</p> : <>
      {error && <p className="store-error" role="alert">{error}</p>}
      {order && <div className="store-success" role="status"><strong>Simulated payment complete</strong><span>Order {order.id} · {money(order.total_cents, order.currency)}. No real charge was made.</span></div>}
      <div className="store-layout"><section className="store-products" aria-labelledby="store-products-title"><div className="store-section-header"><div><h2 id="store-products-title">Explore the store</h2><p>Premium renews for $1 per day in the simulation until you cancel. No real payments are made.</p></div></div>
        <div className="product-grid">{products.map(product => <article className="product-card" key={product.id}><div className="product-badge">{product.kind === 'subscription' ? 'PREMIUM' : 'EXTRA'}</div><h3>{product.name}</h3><p>{product.description}</p><strong className="product-price">{money(product.price_cents, product.currency)}{product.kind === 'subscription' ? ' / day' : ''}</strong>{product.kind === 'subscription' ? <label className="premium-choice"><input type="checkbox" checked={!!cart[product.id]} disabled={busy} onChange={e=>setQuantity(product.id, e.target.checked ? 1 : 0)}/> Add premium subscription</label> : <label>Quantity<input type="number" min="0" max="30" step="1" value={cart[product.id] || 0} disabled={busy} onChange={e=>setQuantity(product.id, Number(e.target.value) || 0)} aria-label={`${product.name} quantity`}/></label>}</article>)}</div>
        {!products.length && !error && <p>No products are available right now.</p>}
      </section><aside className="cart-card"><h2>Your cart</h2>{premium && <><p className="premium-status">Premium: {premium.active ? `active${premium.expires_at ? ` until ${new Date(premium.expires_at).toLocaleString()}` : ''}` : 'not active'}{premium.cancelled ? ' · renewal cancelled' : ''}</p>{premium.active && !premium.cancelled && <button type="button" className="button secondary" disabled={cancelling} onClick={()=>void cancelPremium()}>{cancelling ? 'Cancelling…' : 'Cancel premium renewal'}</button>}</>}
        {selected.length ? <ul>{selected.map(product=><li key={product.id}><span>{product.name}{product.kind === 'subscription' ? ' · first day' : ` × ${cart[product.id]}`}</span><strong>{money(product.price_cents * cart[product.id], product.currency)}</strong></li>)}</ul> : <p className="cart-empty">Your cart is empty. Pick something to get started.</p>}
        <div className="cart-total"><strong>Due today</strong><strong>{money(total)}</strong></div><label className="simulate-choice"><input type="checkbox" checked={decline} disabled={busy} onChange={e=>{setDecline(e.target.checked);idempotency.current=null;}}/> Simulate a declined payment</label><button type="button" className="button store-checkout" disabled={busy || !selected.length} onClick={()=>void checkout()}>{busy ? 'Processing…' : 'Pay with mock Stripe'}</button><p className="cart-disclaimer">Demo payment only. Premium renews for $1/day until cancelled.</p>
      </aside></div>
    </>}
  </main>;
}
