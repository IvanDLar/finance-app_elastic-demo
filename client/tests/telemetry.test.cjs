const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const ts = require('typescript');

function loadTelemetry(fetchImpl, env = {}, replace = () => {}) {
  const exportUrls = [];
  const spans = [];
  const tracer = { startSpan(name, options = {}, parent) {
    const span = { name, options, parent, attributes: {}, statuses: [], ended: false,
      setAttribute(key, value) { this.attributes[key] = value; },
      setStatus(value) { this.statuses.push(value); }, end() { this.ended = true; } };
    spans.push(span); return span;
  }};
  const api = {
    context: { active: () => ({}) },
    trace: { getTracer: () => tracer, setSpan: (ctx, span) => ({ ...ctx, span }) },
    propagation: { inject: (ctx, carrier, setter) => setter.set(carrier, 'traceparent', ctx.span.name) },
    SpanKind: { CLIENT: 2 }, SpanStatusCode: { ERROR: 2 },
  };
  class Provider { addSpanProcessor() {} register() {} }
  const dependencies = { '@opentelemetry/api': api,
    '@opentelemetry/exporter-trace-otlp-http': { OTLPTraceExporter: class {
      constructor({ url }) { exportUrls.push(new URL(url).href); }
    } },
    '@opentelemetry/resources': { Resource: class {} },
    '@opentelemetry/sdk-trace-base': { BatchSpanProcessor: class {} },
    '@opentelemetry/sdk-trace-web': { WebTracerProvider: Provider } };
  const source = fs.readFileSync(require('node:path').join(__dirname, '../app/telemetry.ts'), 'utf8');
  const code = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS } }).outputText;
  const exports = {};
  vm.runInNewContext(code, { exports, require: name => dependencies[name], window: { location: { origin: 'http://localhost:3000', replace } }, process: { env }, Headers, URL, DOMException, fetch: fetchImpl });
  return { apiFetch: exports.apiFetch, spans, exportUrls };
}

test('loads users with same-origin, absolute and malformed trace endpoints', async () => {
  for (const [endpoint, expected] of [
    ['/v1/traces', ['http://localhost:3000/v1/traces']],
    ['http://localhost:4318/v1/traces', ['http://localhost:4318/v1/traces']],
    ['http://[invalid', []],
  ]) {
    const { apiFetch, exportUrls } = loadTelemetry(async url => {
      assert.equal(url.href, 'http://localhost:3000/api/users');
      return { status: 200, ok: true, json: async () => [{ id: 1 }] };
    }, { NEXT_PUBLIC_API_BASE_URL: '/api', NEXT_PUBLIC_OTEL_TRACES_ENDPOINT: endpoint });
    assert.deepEqual(await apiFetch('/users'), [{ id: 1 }]);
    assert.deepEqual(exportUrls, expected);
  }
});

test('propagates an HTTP client child span without transaction data', async () => {
  let request;
  const { apiFetch, spans } = loadTelemetry(async (url, init) => { request = { url, init }; return { status: 200, ok: true, json: async () => ({ ok: true }) }; });
  await apiFetch('/transactions/secret-id?user_id=private', { method: 'DELETE' }, 'transactions.delete');
  assert.equal(spans.length, 2);
  assert.equal(spans[1].options.kind, 2);
  assert.equal(spans[1].parent.span, spans[0]);
  assert.equal(request.init.headers.get('traceparent'), spans[1].name);
  assert.equal(spans[1].options.attributes['peer.service'], 'external-communications');
  assert.equal(spans[1].options.attributes['server.address'], undefined);
  assert.equal(spans[1].options.attributes['server.port'], undefined);
  assert.equal(spans[1].options.attributes['http.request.method'], 'DELETE');
  assert.doesNotMatch(JSON.stringify(spans[1].options.attributes), /secret-id|private/);
  assert.equal(spans[1].attributes['http.response.status_code'], 200);
  assert.ok(spans.every(span => span.ended));
});

test('ends and marks both spans when an HTTP request fails', async () => {
  const { apiFetch, spans } = loadTelemetry(async () => ({ status: 503, ok: false }));
  await assert.rejects(apiFetch('/users'), /503/);
  assert.ok(spans.every(span => span.ended && span.statuses.some(status => status.code === 2)));
});

test('an expired EC2 session returns to the sign-in gate only for same-origin API requests', async () => {
  for (const [enabled, base, redirect] of [['true', '/api', ['/']], ['false', '/api', []], ['true', 'https://example.org/api', []]]) {
    const visits = [];
    const { apiFetch } = loadTelemetry(async () => ({ status: 401, ok: false }), {
      NEXT_PUBLIC_COGNITO_ENABLED: enabled, NEXT_PUBLIC_API_BASE_URL: base,
    }, path => visits.push(path));
    await assert.rejects(apiFetch('/users'), /401/);
    assert.deepEqual(visits, redirect);
  }
});
