const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const ts = require('typescript');

test('demo purchase uses the normal checkout route and stops sending on abort', async () => {
  const abort = new AbortController();
  const calls = [];
  const exports = {};
  const source = fs.readFileSync(path.join(__dirname, '../app/checkoutTraffic.ts'), 'utf8');
  const code = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS } }).outputText;
  vm.runInNewContext(code, {
    exports,
    require: () => ({
      tracedFetch: async (url, init, operation) => {
        calls.push({ url, init, operation, body: JSON.parse(init.body) });
        abort.abort();
        return { status: 202, ok: true };
      },
    }),
    crypto: require('node:crypto').webcrypto,
    AbortSignal, setTimeout,
  });
  await exports.runCheckoutTraffic(abort.signal, Date.now() + 5000);
  assert.equal(calls.length, 1);
  const [request] = calls;
  assert.equal(request.url, '/store/checkout');
  assert.equal(request.operation, 'store.checkout');
  assert.equal(request.init.method, 'POST');
  assert.ok(request.init.signal.aborted);
  assert.equal(request.body.user_id, '00000000-0000-0000-0000-00000000de00');
  assert.equal(request.body.billing_country, 'US');
  assert.deepEqual(request.body.items, [{ product_id: 'theme-pack', quantity: 1 }]);
  assert.match(request.body.idempotency_key, /^[a-f0-9-]{36}$/);
  assert.doesNotMatch(request.init.body, /synthetic|rehearsal|simulate/i);
});
