import { context, propagation, trace, SpanKind, SpanStatusCode } from '@opentelemetry/api';
import { OTLPTraceExporter } from '@opentelemetry/exporter-trace-otlp-http';
import { Resource } from '@opentelemetry/resources';
import { BatchSpanProcessor } from '@opentelemetry/sdk-trace-base';
import { WebTracerProvider } from '@opentelemetry/sdk-trace-web';

let initialized = false;
function initTelemetry() {
  if (initialized || typeof window === 'undefined') return;
  initialized = true;
  const provider = new WebTracerProvider({ resource: new Resource({ 'service.name': 'client-ui', 'service.version': '0.1.0', 'deployment.environment': process.env.NEXT_PUBLIC_DEPLOYMENT_ENVIRONMENT || 'local' }) });
  const endpoint = process.env.NEXT_PUBLIC_OTEL_TRACES_ENDPOINT;
  if (endpoint) {
    try {
      const url = new URL(endpoint, window.location.origin).href;
      provider.addSpanProcessor(new BatchSpanProcessor(new OTLPTraceExporter({ url })));
    } catch {
      console.warn('Browser trace export disabled. Check NEXT_PUBLIC_OTEL_TRACES_ENDPOINT.');
    }
  }
  provider.register();
}

// Return the raw response so diagnostic callers can inspect unsuccessful requests.
export async function tracedFetch(path: string, init: RequestInit = {}, operation = 'api.request'): Promise<Response> {
  initTelemetry();
  const tracer = trace.getTracer('client-ui');
  const parentContext = context.active();
  const operationSpan = tracer.startSpan(operation, {}, parentContext);
  const operationContext = trace.setSpan(parentContext, operationSpan);
  const headers = new Headers(init.headers);
  let httpSpan: ReturnType<typeof tracer.startSpan> | undefined;
  try {
    const url = new URL(`${process.env.NEXT_PUBLIC_API_BASE_URL || 'http://localhost:8080/api'}${path}`, window.location.origin);
    const method = (init.method || 'GET').toUpperCase();
    const knownMethods = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS', 'CONNECT', 'TRACE'];
    const spanMethod = knownMethods.includes(method) ? method : '_OTHER';
    httpSpan = tracer.startSpan(`HTTP ${spanMethod}`, {
      kind: SpanKind.CLIENT,
      attributes: {
        'http.request.method': spanMethod,
        // The configured API base always routes to the external-communications gateway.
        'peer.service': 'external-communications',
        'url.scheme': url.protocol.slice(0, -1),
      },
    }, operationContext);
    if (init.body) headers.set('Content-Type', 'application/json');
    propagation.inject(trace.setSpan(operationContext, httpSpan), headers, { set(carrier, key, value) { carrier.set(key, value); } });
    let response: Response;
    try {
      response = await fetch(url, { ...init, headers });
      if (response.status === 401 && process.env.NEXT_PUBLIC_COGNITO_ENABLED === 'true' && url.origin === window.location.origin) {
        window.location.replace('/');
      }
      httpSpan.setAttribute('http.response.status_code', response.status);
      if (response.status >= 400) {
        httpSpan.setStatus({ code: SpanStatusCode.ERROR });
        operationSpan.setStatus({ code: SpanStatusCode.ERROR });
      }
    } catch (error) {
      if (!(error instanceof DOMException && error.name === 'AbortError')) httpSpan.setStatus({ code: SpanStatusCode.ERROR });
      throw error;
    } finally {
      httpSpan.end();
    }
    return response;
  } catch (error) { operationSpan.setStatus({ code: SpanStatusCode.ERROR }); throw error; }
  finally { operationSpan.end(); }
}

export async function apiFetch(path: string, init: RequestInit = {}, operation = 'api.request') {
  const response = await tracedFetch(path, init, operation);
  if (!response.ok) throw new Error(`Request failed (HTTP ${response.status})`);
  return response.status === 204 ? null : await response.json();
}
