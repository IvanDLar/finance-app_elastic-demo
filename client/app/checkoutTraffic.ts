import { tracedFetch } from './telemetry';

const DEMO_ACCOUNT = '00000000-0000-0000-0000-00000000de00';

export async function runCheckoutTraffic(signal: AbortSignal, endsAt: number) {
  while (!signal.aborted && Date.now() < endsAt) {
    const started = Date.now();
    let interval = 200;
    try {
      const response = await tracedFetch('/store/checkout', {
        method: 'POST',
        signal: AbortSignal.any([signal, AbortSignal.timeout(10_000)]),
        body: JSON.stringify({
          user_id: DEMO_ACCOUNT,
          items: [{ product_id: 'theme-pack', quantity: 1 }],
          idempotency_key: crypto.randomUUID(),
          billing_country: 'US',
        }),
      }, 'store.checkout');
      if ([401, 403, 404].includes(response.status)) return;
      // A rejected enqueue is retried on the next attempt, with a bounded rate.
      if (!response.ok) interval = 1_000;
    } catch {
      interval = 1_000;
    }
    if (!signal.aborted) {
      await new Promise<void>(resolve => setTimeout(resolve, Math.max(0, interval - (Date.now() - started))));
    }
  }
}
