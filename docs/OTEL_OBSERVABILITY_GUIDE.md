> This guide contains historical local Elastic stack examples. The current Compose stack exports to Elastic Cloud managed OTLP. Use the README for deployment.

# OpenTelemetry follow-along guide

> The Collector now exports to Elastic Cloud's managed OTLP endpoint using the
> `ELASTIC_OTLP_ENDPOINT` and `ELASTIC_OTLP_API_KEY` environment variables. The
> local APM Server route shown below is the original architecture and is no
> longer the configured destination.

This guide explains the telemetry path in this repository by following one
transaction request from the React browser to the Go services and then to
Elastic. It covers **traces**, **metrics**, and **logs**, and distinguishes the
responsibility of the application SDKs, the OpenTelemetry Collector, Elastic
APM Server, Elasticsearch, and Kibana.

It describes the configuration currently committed to this repository. The
local stack intentionally has Elastic security disabled; do not reuse its
unauthenticated HTTP endpoints outside a private development environment.

## 1. The mental model

OpenTelemetry is a vendor-neutral observability standard and SDK. The SDK in
an application creates telemetry. It does not persist or visualize it.

| Signal | What it answers | Example in this application |
| --- | --- | --- |
| Trace | What happened across the request path, and where was time spent? | A `POST /api/transactions` spans browser → gateway → users → money → PostgreSQL. |
| Metric | How often, how long, or how much over a time range? | `http.server.request.count` and `http.server.request.duration`. |
| Log | What contextual event or error occurred? | A JSON `request complete` or failure entry, correlated to a trace. |

A **trace** is a tree of work for one logical operation. Each **span** is one
timed operation in that tree. A span has a name, start/end time, attributes,
status, and a parent span when it belongs to a distributed trace.

```mermaid
flowchart LR
  B[React client-ui] -->|HTTP + traceparent| G[external-communications]
  G -->|HTTP + traceparent| U[users]
  G -->|HTTP + traceparent| M[money]
  U --> UD[(users-db)]
  M --> MD[(money-db)]

  B -. browser OTLP/HTTP traces .-> C[OTel Collector]
  G -. OTLP/HTTP traces + metrics .-> C
  U -. OTLP/HTTP traces + metrics .-> C
  M -. OTLP/HTTP traces + metrics .-> C
  L[JSON log volumes] -. filelog .-> C
  C -->|OTLP/HTTP| A[Elastic APM Server]
  A --> E[(Elasticsearch)]
  E --> K[Kibana]
```

The important separation is:

1. The **instrumented application** creates signals and sends them to the
   Collector using OTLP.
2. The **Collector** receives, enriches, batches, and routes signals. It is
   not the database or UI.
3. **APM Server** receives OTLP, translates it for Elastic APM storage, and
   writes to Elasticsearch.
4. **Elasticsearch** stores documents; **Kibana** queries and visualizes them.

## 2. What starts a trace in this project

The React client wraps API calls in `tracedFetch`. The implementation lives in
[`client/src/telemetry.ts`](../client/src/telemetry.ts).

```ts
const span = tracer.startSpan(spanName)
const traceContext = trace.setSpan(context.active(), span)
const headers = new Headers(init.headers)

propagation.inject(traceContext, headers, {
  set(carrier, key, value) { carrier.set(key, value) },
})
const response = await fetch(input, { ...init, headers })
span.setAttribute('http.response.status_code', response.status)
span.end()
```

`tracer.startSpan` creates the browser span. `propagation.inject` serializes
the active trace context into request headers, most importantly the W3C
`traceparent` header. The browser sends that header to
`external-communications` with the normal API request.

The UI and API Explorer both use this helper, so either CRUD actions or an API
Explorer request can demonstrate propagation. See its call sites in
[`client/src/main.tsx`](../client/src/main.tsx).

The provider setup in the same file establishes the browser identity and
export destination:

```ts
const provider = new WebTracerProvider({
  resource: new Resource({
    [SemanticResourceAttributes.SERVICE_NAME]: 'client-ui',
    [SemanticResourceAttributes.SERVICE_VERSION]: '0.1.0',
    [SemanticResourceAttributes.DEPLOYMENT_ENVIRONMENT]: 'local',
  }),
})

provider.addSpanProcessor(new BatchSpanProcessor(
  new OTLPTraceExporter({ url: endpoint })
))
provider.register()
```

The resource identifies which service produced a signal. A span processor
buffers completed spans; the OTLP exporter serializes them over HTTP. Docker
builds the UI with `VITE_OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` set to
`http://localhost:4318/v1/traces`, which is the Collector endpoint exposed to
the browser. The Collector CORS configuration explicitly permits
`http://localhost:3000`.

> The browser currently exports traces only. Browser logs and browser metrics
> are not configured in this demo.

## 3. Go SDK initialization: resource, providers, and exporters

All Go services share [`services/internal/telemetry/telemetry.go`](../services/internal/telemetry/telemetry.go).
Each process calls `telemetry.New` during startup, for example in
[`services/cmd/money/main.go`](../services/cmd/money/main.go):

```go
tel, err := telemetry.New(ctx, envOr("OTEL_SERVICE_NAME", "money"))
if err != nil {
    panic(fmt.Errorf("initialize telemetry: %w", err))
}
defer tel.Shutdown(context.Background())
```

The shared initializer builds a resource and two signal-specific exporters:

```go
res, err := resource.New(ctx,
    resource.WithAttributes(
        attribute.String("service.name", serviceName),
        attribute.String("service.version", envOr("SERVICE_VERSION", "0.1.0")),
        attribute.String("deployment.environment", environment),
    ),
)

traceExporter, err := otlptracehttp.New(ctx,
    otlptracehttp.WithEndpointURL(endpoint+"/v1/traces"))
meterExporter, err := otlpmetrichttp.New(ctx,
    otlpmetrichttp.WithEndpointURL(endpoint+"/v1/metrics"))
```

Then it constructs providers that own buffering and delivery:

```go
tracerProvider := sdktrace.NewTracerProvider(
    sdktrace.WithBatcher(traceExporter),
    sdktrace.WithResource(res),
)
meterProvider := sdkmetric.NewMeterProvider(
    sdkmetric.WithResource(res),
    sdkmetric.WithReader(
        sdkmetric.NewPeriodicReader(meterExporter, sdkmetric.WithInterval(5*time.Second)),
    ),
)
otel.SetTracerProvider(tracerProvider)
otel.SetMeterProvider(meterProvider)
otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
    propagation.TraceContext{}, propagation.Baggage{},
))
```

Interpret this in order:

- A **resource** is metadata shared by every signal from a process. `service.name`
  is the key field Kibana uses to group APM services.
- The trace exporter sends completed spans to `/v1/traces`. `WithBatcher` sends
  batches rather than an HTTP request per span.
- The metric exporter sends metric aggregations to `/v1/metrics`. The periodic
  reader exports every five seconds, so metrics do not appear immediately after
  a single request.
- `SetTracerProvider` and `SetMeterProvider` install these as the process-wide
  defaults used by instrumentation libraries such as `otelhttp`.
- The W3C Trace Context propagator makes incoming `traceparent` headers
  readable and outgoing headers writable. `Baggage` is enabled for propagation,
  but this application does not put user or transaction data into baggage.

In Docker Compose, every Go service receives:

| Variable | Example value | Effect |
| --- | --- | --- |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `http://otel-collector:4318` | Base OTLP/HTTP address used by the Go exporters. |
| `OTEL_SERVICE_NAME` | `money` | Service resource name passed at startup. |
| `DEPLOYMENT_ENVIRONMENT` | `local` (the code default) | Resource environment. |
| `LOG_PATH` | `/var/log/apps/money/application.json` | Also writes structured logs to a Collector-mounted volume. |

`OTEL_RESOURCE_ATTRIBUTES` is present in Compose for compatibility and future
configuration, but the shared helper explicitly constructs its resource from
the variables shown above. Do not assume changing that one Compose variable
alone will override `service.name` in the current implementation.

## 4. Server spans and distributed context propagation

The `HTTP` helper applies `otelhttp` to each route. The central code is:

```go
func (s *Service) HTTP(operation string, next http.Handler) http.Handler {
    wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        // record custom metrics and a correlated completion log
        next.ServeHTTP(recorder, r)
    })
    return otelhttp.NewHandler(wrapped, operation)
}
```

[`otelhttp.NewHandler`](https://pkg.go.dev/go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp)
performs two jobs automatically:

1. It extracts a valid incoming `traceparent` from the request and starts a
   server span with that remote context as its parent.
2. It makes the server span current in `r.Context()`, so downstream code can
   create child spans and logs can retrieve the current trace ID.

Routes are registered through the helper. The Money service is a concise
example in [`services/cmd/money/main.go`](../services/cmd/money/main.go):

```go
mux.Handle("GET /v1/transactions", tel.HTTP("GET /v1/transactions", handler.List))
mux.Handle("POST /v1/transactions", tel.HTTP("POST /v1/transactions", handler.Create))
```

The gateway sends outgoing HTTP calls with the corresponding client-side
instrumentation:

```go
func (s *Service) Client() *http.Client {
    return &http.Client{
        Timeout: 5 * time.Second,
        Transport: otelhttp.NewTransport(http.DefaultTransport),
    }
}
```

When the gateway uses this client with the request context, `otelhttp` creates
an HTTP client child span and injects the same trace context into the `users`
or `money` request. Their `otelhttp` server handlers extract it again.

For a create transaction, the desired parent/child shape is approximately:

```text
client-ui: POST /api/transactions
└─ external-communications: POST /api/transactions
   ├─ external-communications: HTTP GET users
   │  └─ users: GET /v1/users/{id}
   │     └─ users: database lookup
   └─ external-communications: HTTP POST money
      └─ money: POST /v1/transactions
         └─ money: database insert
```

Names can differ slightly because `otelhttp` creates HTTP spans and handlers
also add operation spans. The key verification is that all spans share the
same trace ID and preserve parentage across service boundaries.

## 5. Manual spans: business operations and database work

Automatic HTTP instrumentation cannot know which domain action is meaningful
to you. The helper provides a small, readable API for that application-level
work:

```go
func (s *Service) StartSpan(ctx context.Context, operation string) (context.Context, trace.Span) {
    return s.Tracer.Start(ctx, operation)
}

func (s *Service) StartDatabaseSpan(ctx context.Context, namespace, operation string) (context.Context, trace.Span) {
    // The real helper also includes the configured database name and address.
    return s.Tracer.Start(ctx, operation,
        trace.WithSpanKind(trace.SpanKindClient),
        trace.WithAttributes(
            attribute.String("db.system", "postgresql"),
            attribute.String("db.namespace", namespace),
            attribute.String("db.name", namespace),
            attribute.String("peer.service", "postgresql/"+namespace),
        ),
    )
}
```

At startup each database-backed service calls `ConfigurePostgres` with its
database URI. The helper extracts only the database name, host and port for
span attributes; it does not export the URI, username, password or query
parameters. For non-URI DSNs it falls back to the logical namespace. Stable
`peer.service` values distinguish the Users, Money and Payments dependencies
in Elastic intake paths that otherwise group destinations by database type.

The Users gateway demonstrates the intended pattern in
[`services/cmd/users/gateway.go`](../services/cmd/users/gateway.go):

```go
func (g *UsersGateway) List(ctx context.Context) ([]User, error) {
    ctx, span := g.telemetry.StartDatabaseSpan(ctx, "users", "users.db.list")
    defer span.End()

    rows, err := g.db.QueryContext(ctx, `SELECT id, email, display_name, tier, created_at, updated_at FROM users ORDER BY created_at`)
    if err != nil {
        g.telemetry.Fail(ctx, span, "list users query failed", err)
        return nil, err
    }
    // map rows into User entities
}
```

The new child span inherits the current HTTP span via `ctx`. `defer span.End()`
must appear immediately after starting it; otherwise timing and export are
unreliable. The database helper adds only bounded technical attributes. It
does **not** record SQL text, e-mail addresses, descriptions, amounts, or IDs
as span attributes.

When an error matters operationally, use `Fail`:

```go
func (s *Service) Fail(ctx context.Context, span trace.Span, message string, err error) {
    span.RecordError(err)
    span.SetStatus(codes.Error, message)
    s.Log(ctx, slog.LevelError, message, "error", err.Error())
}
```

This produces both a failed span and one trace-correlated JSON error log. It
does not send the error as a separate metric; error rates can be derived from
failed spans or a deliberately designed bounded metric.

## 6. Metrics: what is emitted and why it is safe

The shared helper declares its application measurements once:

```go
requests, err := meter.Int64Counter(
    "http.server.request.count",
    metric.WithDescription("HTTP requests served"),
)
duration, err := meter.Float64Histogram(
    "http.server.request.duration",
    metric.WithUnit("ms"),
    metric.WithDescription("HTTP request duration"),
)
```

After each HTTP handler returns, the wrapper records a data point:

```go
attributes := []attribute.KeyValue{
    attribute.String("http.request.method", r.Method),
    attribute.String("http.route", operation),
    attribute.Int("http.response.status_code", recorder.status),
}
s.requests.Add(r.Context(), 1, metric.WithAttributes(attributes...))
s.duration.Record(r.Context(), elapsedMilliseconds, metric.WithAttributes(attributes...))
```

A counter is suitable for totals; a histogram is suitable for latency
distributions and percentiles. The attributes are deliberately low-cardinality:
method, fixed route template, and status. Avoid attributes such as user ID,
transaction ID, description, URL query string, random error message, or SQL
statement. Each unique attribute combination is a distinct metric time series,
so unbounded values make metrics expensive and difficult to query.

The SDK may also emit runtime/process metrics depending on the SDK version and
enabled defaults. Treat the two names above as the stable, application-owned
metrics guaranteed by this code.

## 7. Logs: structured output and trace correlation

The project does not use an OpenTelemetry Go logging SDK. Instead, it uses
Go's `slog` to write structured JSON, then the Collector reads those files.
This is a common incremental approach for existing applications.

[`telemetry.Log`](../services/internal/telemetry/telemetry.go) enriches every
log with IDs from the active span:

```go
func (s *Service) Log(ctx context.Context, level slog.Level, message string, attributes ...any) {
    fields := append([]any{}, attributes...)
    if spanContext := trace.SpanContextFromContext(ctx); spanContext.IsValid() {
        fields = append(fields,
            "trace_id", spanContext.TraceID().String(),
            "span_id", spanContext.SpanID().String(),
        )
    }
    s.Logger.Log(ctx, level, message, fields...)
}
```

The request wrapper calls it after a response:

```go
s.Log(r.Context(), slog.LevelInfo, "request complete",
    "method", r.Method,
    "route", operation,
    "status", recorder.status,
    "duration_ms", time.Since(started).Milliseconds(),
)
```

`newLogger` writes the same JSON entry to stdout and, when `LOG_PATH` is set,
to a service-specific file. Compose mounts those paths as named volumes into
both the application and the Collector. This preserves stdout for ordinary
Docker debugging while giving the `filelog` receiver a stable source.

The IDs appear as JSON log fields named `trace_id` and `span_id`. They are
useful for correlation, but they are not automatically the same as Elastic's
canonical `trace.id` field until the ingestion/mapping path maps them. If a
Kibana query does not correlate them automatically, search for the literal
`trace_id` field and compare it with the trace's ID.

Never place bearer tokens, passwords, session IDs, full request bodies, email
addresses, transaction descriptions, or amounts in logs by default. Logs are
high-value debugging data but typically have broad retention and access.

## 8. The Collector: receiver → processor → exporter

The full configuration is in
[`observability/otel-collector.yml`](../observability/otel-collector.yml).
Read a pipeline from left to right:

```yaml
service:
  pipelines:
    traces:
      receivers: [otlp]
      processors: [memory_limiter, batch]
      exporters: [otlphttp/elastic-apm, debug]
```

- A **receiver** accepts telemetry. `otlp` listens on OTLP/gRPC `4317` and
  OTLP/HTTP `4318`. Browser and Go traffic both use OTLP/HTTP in this project.
- A **processor** transforms, protects, or buffers data. `memory_limiter`
  refuses excess load before the Collector exhausts memory; `batch` groups
  signal records before export.
- An **exporter** sends telemetry somewhere else. `otlphttp/elastic-apm`
  sends it to APM Server. `debug` writes a concise representation to Collector
  logs, giving a second route for diagnosis.

The OTLP receiver includes the CORS policy needed by the browser:

```yaml
otlp:
  protocols:
    http:
      endpoint: 0.0.0.0:4318
      cors:
        allowed_origins: [http://localhost:3000]
        allowed_headers: [content-type, traceparent, tracestate]
```

Logs follow a different receiver path. The `filelog/users` receiver tails
JSON written by the Users service:

```yaml
filelog/users:
  include: [/var/log/apps/users/*.json]
  start_at: beginning
  operators:
    - type: json_parser
      timestamp:
        parse_from: attributes.time
        layout: '%Y-%m-%dT%H:%M:%S.%f%z'
```

Each log pipeline adds resource fields because a plain JSON file cannot supply
the service resource itself:

```yaml
logs/users:
  receivers: [filelog/users]
  processors: [memory_limiter, resource/logs-users, batch]
  exporters: [otlphttp/elastic-apm, debug]
```

`resource/logs-users` sets `service.name: users` and
`deployment.environment: local`. Money and external communications have their
own equivalent receivers and resource processors.

## 9. Collector export and Elastic ingestion

The relevant exporter is deliberately small:

```yaml
exporters:
  otlphttp/elastic-apm:
    endpoint: http://apm-server:8200
    tls:
      insecure: true
```

`tls.insecure: true` is appropriate only because all of these containers share
a local Docker network and APM Server itself is unauthenticated in this demo.
The Collector sends OTLP paths (such as `/v1/traces`) to APM Server. APM Server
is configured to write to the Elasticsearch container:

```yaml
# observability/apm-server.yml
output.elasticsearch:
  hosts: ["http://elasticsearch:9200"]
```

In a shared, staging, or production environment, change the design rather
than simply exposing these ports:

1. Enable Elasticsearch/Kibana/APM Server security and TLS.
2. Give the Collector the least-privileged authentication material required by
   the Elastic intake endpoint (typically an API key in a secret).
3. Configure the Collector's `otlphttp` exporter with the HTTPS endpoint and
   trust configuration.
4. Restrict browser CORS to the deployed UI origin; ideally route browser
   telemetry through a controlled intake or gateway.
5. Keep sensitive business values out of span attributes and log fields even
   if transport security is enabled.

Elastic endpoint security/audit events are separate from application APM
telemetry. The traces and logs here let you observe endpoint behavior, errors,
and latency; they do not by themselves enable Elastic security auditing or
authenticate the demo API.

## 10. Run, generate data, and verify each hop

Start the stack from the repository root:

```bash
docker compose up --build
```

After all health checks are ready, use the UI at `http://localhost:3000` to
create, update, and delete a transaction. Alternatively, use the API Explorer
in the UI to issue a gateway request without using the main CRUD form.

### Verify in increasing distance order

1. **Browser to Collector.** In browser developer tools, a request to
   `http://localhost:4318/v1/traces` should complete. A CORS error means the
   UI origin or allowed headers do not match the Collector configuration.

2. **Collector receipt.** Run:

   ```bash
   docker compose logs -f otel-collector
   ```

   The `debug` exporter should report traces after requests, metrics within
   roughly five seconds, and log records after the application writes them.

3. **Application logs.** Inspect the application's JSON stream:

   ```bash
   docker compose logs external-communications
   docker compose logs users
   docker compose logs money
   ```

   For one request, compare the `trace_id` in gateway and downstream service
   entries. Matching IDs prove context propagation even before opening Kibana.

4. **APM Server delivery.** If Collector debug output is present but Kibana is
   empty, inspect the next hop:

   ```bash
   docker compose logs apm-server
   docker compose logs elasticsearch
   ```

5. **Kibana.** Open `http://localhost:5601`, then use **Observability → APM →
   Services**. Look for `client-ui`, `external-communications`, `users`, and
   `money`. Open a trace and expand its spans to view the end-to-end tree.

6. **Discover / ES|QL.** The exact data stream names can vary by Elastic
   version and APM configuration. First inspect what exists:

   ```bash
   curl -s http://localhost:9200/_data_stream?pretty
   ```

   In an ES|QL-capable Discover session, replace the source below with the
   matching trace data stream from that result:

   ```esql
   FROM traces-apm-*
   | SORT @timestamp DESC
   | KEEP @timestamp, service.name, trace.id, span.name, event.outcome
   | LIMIT 50
   ```

   Equivalent exploration starting points are `metrics-apm-*` for metrics and
   `logs-apm-*` for logs, if those streams are present in the selected Elastic
   version. Use Discover's field list to confirm actual field names rather
   than assuming a non-existent mapping. The JSON logs may expose the custom
   `trace_id` field instead of `trace.id`.

## 11. Troubleshooting map

| Symptom | Most likely boundary | Checks and fixes |
| --- | --- | --- |
| UI works but no `client-ui` spans | Browser → Collector | Check DevTools network/CORS, `VITE_OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`, and port `4318`. Rebuild `client-ui` after changing a Vite build argument. |
| Each service has a separate trace | HTTP propagation | Ensure calls use the request context and `tel.Client()`, not a plain `http.Client`. Ensure proxy layers retain `traceparent`. |
| Go service fails at startup | SDK → Collector | Confirm `OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318`, Collector health, and Docker DNS/network. |
| Spans arrive but metrics seem absent | Metric periodic export | Wait at least 5–10 seconds after traffic and inspect Collector debug logs. |
| No application logs in Collector | File volume → `filelog` | Check `LOG_PATH`, service/Collector volume mounts, and JSON parser errors in Collector logs. |
| Collector debug output exists but Kibana is empty | Collector → APM Server → Elasticsearch | Inspect APM Server/Elasticsearch logs, health, disk space, and index/data stream creation. |
| Kibana says “server is not ready yet” | Elasticsearch → Kibana | Check Elasticsearch health and host disk. Elasticsearch can block allocation at its disk watermarks; Kibana waits for its saved-object indices. |
| APM Server is unhealthy | Elasticsearch prerequisites | Check Elasticsearch is reachable, `vm.max_map_count=262144` on Linux, and sufficient free host disk. |

## 12. Adding a new instrumented endpoint

Use this checklist when extending the API:

1. Register the route through `tel.HTTP("METHOD /stable-route", handler)`.
   Prefer a stable route template, never an ID-filled route name.
2. Pass `r.Context()` into controllers, gateways, and outgoing HTTP requests.
3. Surround meaningful domain/database operations with `StartSpan` or
   `StartDatabaseSpan`, defer `span.End()`, and use `tel.Fail` at the boundary
   that handles an important error.
4. Use `tel.Client()` for outbound service calls so it creates child HTTP spans
   and injects propagation headers.
5. Add metric attributes only when their possible values are finite and useful.
6. Use `tel.Log(ctx, ...)` for structured, trace-correlated logs. Keep PII,
   secrets, bodies, and high-cardinality values out.
7. Exercise the route, watch Collector `debug` output, and then verify service
   and trace shape in Kibana.

This sequence keeps instrumentation readable in the business code while
centralizing exporter, metric, log, and propagation mechanics in one shared
helper.

## Transaction queries and profile preferences

Dashboard pagination and the Transactions page send JSON filters to
`POST /api/transactions/query`. Profile preferences use
`GET /api/me/preferences` and `PATCH /api/me/preferences`. The browser, gateway,
domain service, and PostgreSQL operations propagate the W3C trace context.

Use `http.server.request.count` and `http.server.request.duration` to track
traffic and latency by route and status. The `finance.operation.error.count`
counter adds a bounded `operation` and `reason` for failures such as rejected
filters, invalid page sizes, database errors, and unavailable services. Group
that counter by service when investigating a distributed failure.

Find the corresponding `finance operation failed` JSON log and use its
`trace_id` to open the distributed trace. The `span_id` identifies the span
that logged the failure. Logs and spans use fixed reason codes and omit
filter values, user IDs, transaction details, and raw database error text.

## Kafka payment traces

The gateway's `payments.enqueue` producer and the payment service's
`payments.process` consumer use the helpers in
[`kafka.go`](../services/internal/telemetry/kafka.go). They emit Kafka's system,
topic, broker address/port and operation. The consumer also records its group,
partition and offset. Both newer and legacy messaging attribute names are
emitted where needed for Elastic intake compatibility. The W3C trace context
continues across the Kafka message headers.

The span helpers never accept or record the Kafka message key, checkout body,
user ID, cart, or arbitrary headers. Kafka still stores the user ID as its
partition key and the cart in the message body because processing requires
them; those values are not telemetry. The local Kafka broker is intended for a
trusted development network. These tracing attributes do not measure Kafka
consumer lag: that requires broker/consumer metrics or Kafka's command-line
consumer-group tools.

## EC2 container infrastructure

The Docker Stats collector sends per-container metrics to
`metrics-dockerstatsreceiver.otel-*`. The Go services include the same full
`container.id` on their OpenTelemetry traces and metrics. In Applications,
select the `ec2` environment and open a service’s **Infrastructure →
Containers** tab. Use **Compare metrics in Discover** to inspect container
metrics. Browser spans come from the browser and have no Docker container
ID. The Next.js container, Kafka, and databases still have Docker Stats
metrics and can be found directly in Metrics in Discover by container name.

## Checkout availability rehearsal

Sign in to Coinleaf on EC2 and open **Store → Checkout availability demo**.
The mode is shared across signed-in sessions. **Healthy traffic** sends up to
five synthetic checkouts per second for 75 minutes. **Gradual degradation**
runs for 15 minutes and targets 0.20%, 0.40%, then 0.80% failures in five-minute
stages, with an immediate failure on the first synthetic checkout.
**Severe degradation (up to 40%)** ramps from 0% to 40% over five minutes,
holds there for five minutes, then stops. Choose **Healthy traffic** to
demonstrate recovery or **Stopped** to end either run early.
Restarting external-communications resets the mode.

Every probe goes through the existing `payments.enqueue` producer in
external-communications, the `payment-requests` Kafka topic, and the
`payments.process` consumer in Payments. The synthetic checkout sends the
valid two-letter billing country `US`. During degradation, selected probes
exercise a faulty mapping that expands it to `USA`. The Payments entity
accepts supported two-letter country codes, so the mapping fails before
`POST /mock-stripe`. Healthy probes map successfully and call the provider.
Payments acknowledges the synthetic outcomes without writing checkout
results, orders, or subscriptions. Ordinary checkout messages continue
through the existing order flow.

### Measure the incident in Elastic

Use the Payments completion logs in Discover. For managed OTLP, start with
`logs-coinleaf.payments.otel-*` and confirm the field names before saving an
occurrence-based Custom query SLO.

- **Query filter** `service.name: "payments" and attributes.operation: "payments.checkout.rehearsal"`
- **Error logs** Add `and log.level: "ERROR"` to the query filter.
- **Total query** `attributes.outcome: *`
- **Good query** `attributes.outcome: "success"`

This measures successful **consumed rehearsal probes**. Track Kafka publish
errors or missing completion volume separately to detect failures before
consumption. For the rehearsal, configure a **99.99%** rolling 30-day
objective and a **2× burn rate** rule with a one-hour long lookback and a
five-minute short lookback. Alert timing depends on the observed traffic
and ingest delay. [Elastic SLO setup](https://www.elastic.co/docs/solutions/observability/incident-management/create-an-slo) · [Burn rate rules](https://www.elastic.co/docs/solutions/observability/incident-management/create-an-slo-burn-rate-rule)

In APM, open **payments** and select the `payments.process` transaction to
follow its failed transaction rate. Select **Request** as the transaction
type for new traces. Payments assigns the Elastic request category to Kafka
checkout processing so it contributes to the service inventory rate. The
spans retain their Kafka consumer kind and messaging attributes. The
inventory rate also includes other Payments requests, so use
`payments.process` to isolate the rehearsal ramp.
Open a failed trace and follow it from
`payments.enqueue` to `payments.process`. The Payments transaction shows
`error.type: billing_country_mapping_error`. Its child
`payments.map_request` span shows `US` as the input and `USA` as the mapped
value and records an exception with its Go stack. The correlated Payments
error log carries the same stack in `attributes.exception.stacktrace`.
A healthy trace continues past mapping to Mock Stripe. In Discover,
add `and attributes.reason: "billing_country_mapping_error"` to the Payments
query to isolate the injected failures. Switch back to **Healthy traffic** and
verify fresh successful completion records.
