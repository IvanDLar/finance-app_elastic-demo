import { context, propagation, trace, SpanStatusCode } from '@opentelemetry/api'
import { OTLPTraceExporter } from '@opentelemetry/exporter-trace-otlp-http'
import { Resource } from '@opentelemetry/resources'
import { BatchSpanProcessor } from '@opentelemetry/sdk-trace-base'
import { WebTracerProvider } from '@opentelemetry/sdk-trace-web'
import { SemanticResourceAttributes } from '@opentelemetry/semantic-conventions'

const endpoint = import.meta.env.VITE_OTEL_EXPORTER_OTLP_TRACES_ENDPOINT

const provider = new WebTracerProvider({
  resource: new Resource({
    [SemanticResourceAttributes.SERVICE_NAME]: 'client-ui',
    [SemanticResourceAttributes.SERVICE_VERSION]: '0.1.0',
    [SemanticResourceAttributes.DEPLOYMENT_ENVIRONMENT]: 'local',
  }),
})

if (endpoint) {
  provider.addSpanProcessor(new BatchSpanProcessor(new OTLPTraceExporter({ url: endpoint })))
}
provider.register()

export const tracer = trace.getTracer('client-ui')

export async function tracedFetch(input: RequestInfo | URL, init: RequestInit, spanName: string): Promise<Response> {
  const span = tracer.startSpan(spanName)
  const traceContext = trace.setSpan(context.active(), span)
  const headers = new Headers(init.headers)
  propagation.inject(traceContext, headers, {
    set(carrier, key, value) {
      carrier.set(key, value)
    },
  })
  try {
    const response = await fetch(input, { ...init, headers })
    span.setAttribute('http.response.status_code', response.status)
    if (!response.ok) {
      span.setStatus({ code: SpanStatusCode.ERROR, message: `HTTP ${response.status}` })
    }
    return response
  } catch (error) {
    span.recordException(error instanceof Error ? error : String(error))
    span.setStatus({ code: SpanStatusCode.ERROR })
    throw error
  } finally {
    span.end()
  }
}
