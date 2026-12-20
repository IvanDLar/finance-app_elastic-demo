package telemetry

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// Service owns the telemetry lifecycle and small, intentionally useful HTTP metrics.
type Service struct {
	Logger   *slog.Logger
	Tracer   trace.Tracer
	requests metric.Int64Counter
	failures metric.Int64Counter
	duration metric.Float64Histogram
	shutdown func(context.Context) error
	database postgresIdentity
}

func New(ctx context.Context, serviceName string) (*Service, error) {
	endpoint := envOr("OTEL_EXPORTER_OTLP_ENDPOINT", "http://otel-collector:4318")
	environment := envOr("DEPLOYMENT_ENVIRONMENT", "local")
	res, err := resource.New(ctx,
		resource.WithTelemetrySDK(),
		resource.WithFromEnv(),
		resource.WithDetectors(dockerContainerDetector{}),
		resource.WithAttributes(
			attribute.String("service.name", serviceName),
			attribute.String("service.version", envOr("SERVICE_VERSION", "0.1.0")),
			attribute.String("deployment.environment", environment),
		),
	)
	if err != nil {
		return nil, err
	}

	traceExporter, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(endpoint+"/v1/traces"))
	if err != nil {
		return nil, err
	}
	meterExporter, err := otlpmetrichttp.New(ctx, otlpmetrichttp.WithEndpointURL(endpoint+"/v1/metrics"))
	if err != nil {
		return nil, err
	}

	tracerProvider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(traceExporter), sdktrace.WithResource(res))
	meterProvider := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(res),
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(meterExporter, sdkmetric.WithInterval(5*time.Second))),
	)
	otel.SetTracerProvider(tracerProvider)
	otel.SetMeterProvider(meterProvider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))

	logger, closeLog, err := newLogger()
	if err != nil {
		return nil, err
	}
	meter := meterProvider.Meter(serviceName)
	requests, err := meter.Int64Counter("http.server.request.count", metric.WithDescription("HTTP requests served"))
	if err != nil {
		return nil, err
	}
	failures, err := meter.Int64Counter("finance.operation.error.count", metric.WithDescription("Failed finance operations by bounded reason"))
	if err != nil {
		return nil, err
	}
	duration, err := meter.Float64Histogram("http.server.request.duration", metric.WithUnit("ms"), metric.WithDescription("HTTP request duration"))
	if err != nil {
		return nil, err
	}

	return &Service{
		Logger: logger, Tracer: tracerProvider.Tracer(serviceName), requests: requests, failures: failures, duration: duration,
		shutdown: func(shutdownCtx context.Context) error {
			return errors.Join(meterProvider.Shutdown(shutdownCtx), tracerProvider.Shutdown(shutdownCtx), closeLog())
		},
	}, nil
}

func (s *Service) Shutdown(ctx context.Context) error { return s.shutdown(ctx) }

// StartSpan creates an application span using the service tracer.
// Handlers should defer End immediately after calling this helper.
func (s *Service) StartSpan(ctx context.Context, operation string) (context.Context, trace.Span) {
	return s.Tracer.Start(ctx, operation)
}

type postgresIdentity struct {
	name string
	host string
	port int
}

// ConfigurePostgres extracts only non-credential destination fields from a
// PostgreSQL URI. Call once during startup, before starting request handlers.
// Unsupported DSN formats leave the logical namespace as the identity.
func (s *Service) ConfigurePostgres(dsn string) {
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return
	}
	identity := postgresIdentity{name: strings.TrimPrefix(u.Path, "/"), host: u.Hostname()}
	if identity.host != "" {
		identity.port = 5432
		if u.Port() != "" {
			port, err := strconv.Atoi(u.Port())
			if err == nil && port > 0 && port <= 65535 {
				identity.port = port
			} else {
				identity.port = 0
			}
		}
	}
	s.database = identity
}

// StartDatabaseSpan records database identity without SQL, credentials, or business data.
func (s *Service) StartDatabaseSpan(ctx context.Context, namespace, operation string) (context.Context, trace.Span) {
	name := s.database.name
	if name == "" {
		name = namespace
	}
	attrs := []attribute.KeyValue{
		attribute.String("db.system", "postgresql"),
		attribute.String("db.namespace", name),
		attribute.String("db.name", name), // compatibility with older Elastic OTLP intake
		attribute.String("peer.service", "postgresql/"+namespace),
	}
	if s.database.host != "" {
		attrs = append(attrs, attribute.String("server.address", s.database.host))
	}
	if s.database.port != 0 {
		attrs = append(attrs, attribute.Int("server.port", s.database.port))
	}
	return s.Tracer.Start(ctx, operation,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attrs...),
	)
}

// Fail marks a span as failed and emits one trace-correlated JSON error log entry.
// Use it at an HTTP or upstream boundary where an error becomes operationally significant.
func (s *Service) Fail(ctx context.Context, span trace.Span, message string, err error) {
	if err == nil {
		return
	}
	span.RecordError(err)
	span.SetStatus(codes.Error, message)
	s.Log(ctx, slog.LevelError, message, "error", err.Error())
}

// OperationError accepts only static operation and reason labels. Database errors
// and request values can contain financial data, so never export their raw text.
func (s *Service) OperationError(ctx context.Context, operation, reason string) {
	span := trace.SpanFromContext(ctx)
	span.SetStatus(codes.Error, reason)
	span.SetAttributes(attribute.String("error.type", reason))
	s.failures.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", operation), attribute.String("reason", reason)))
	s.Log(ctx, slog.LevelError, "finance operation failed", "operation", operation, "reason", reason)
}

// HTTPWithoutQuery strips unneeded parameters before automatic instrumentation.
func (s *Service) HTTPWithoutQuery(operation string, handler http.Handler) http.Handler {
	wrapped := s.HTTP(operation, handler)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clone := r.Clone(r.Context())
		clone.URL.RawQuery = ""
		clone.RequestURI = clone.URL.EscapedPath()
		wrapped.ServeHTTP(w, clone)
	})
}

// SetHTTPStatus attaches an upstream or proxied response status to the active span.
func (s *Service) SetHTTPStatus(span trace.Span, status int) {
	span.SetAttributes(attribute.Int("http.response.status_code", status))
}

// HTTP records one server span and request metrics. An empty operation uses
// the request's matched pattern for the transaction name.
func (s *Service) HTTP(operation string, next http.Handler) http.Handler {
	name := func(_ string, r *http.Request) string {
		if operation == "" {
			return r.Pattern
		}
		return operation
	}
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		operation := name(operation, r)
		started := time.Now()
		recorder := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		attributes := []attribute.KeyValue{
			attribute.String("http.request.method", r.Method),
			attribute.String("http.route", operation),
			attribute.Int("http.response.status_code", recorder.status),
		}
		s.requests.Add(r.Context(), 1, metric.WithAttributes(attributes...))
		s.duration.Record(r.Context(), float64(time.Since(started).Microseconds())/1000, metric.WithAttributes(attributes...))
		s.Log(r.Context(), slog.LevelInfo, "request complete", "method", r.Method, "route", operation, "status", recorder.status, "duration_ms", time.Since(started).Milliseconds())
	})
	return otelhttp.NewHandler(wrapped, operation, otelhttp.WithSpanNameFormatter(name))
}

func (s *Service) Client() *http.Client {
	return &http.Client{Timeout: 5 * time.Second, Transport: otelhttp.NewTransport(http.DefaultTransport)}
}

// ElasticsearchClient identifies analytics requests as Elasticsearch dependencies.
func (s *Service) ElasticsearchClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: otelhttp.NewTransport(http.DefaultTransport, otelhttp.WithSpanOptions(
			trace.WithAttributes(
				attribute.String("db.system.name", "elasticsearch"),
				attribute.String("db.system", "elasticsearch"), // compatibility with older Elastic OTLP intake
				attribute.String("peer.service", "elasticsearch"),
			),
		)),
	}
}

func (s *Service) Log(ctx context.Context, level slog.Level, message string, attributes ...any) {
	fields := append([]any{}, attributes...)
	if spanContext := trace.SpanContextFromContext(ctx); spanContext.IsValid() {
		fields = append(fields, "trace_id", spanContext.TraceID().String(), "span_id", spanContext.SpanID().String())
	}
	s.Logger.Log(ctx, level, message, fields...)
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func newLogger() (*slog.Logger, func() error, error) {
	var writers []io.Writer = []io.Writer{os.Stdout}
	var file *os.File

	if logPath := os.Getenv("LOG_PATH"); logPath != "" {
		if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
			return nil, nil, err
		}
		opened, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, nil, err
		}
		file = opened
		writers = append(writers, file)
	}
	logger := slog.New(slog.NewJSONHandler(io.MultiWriter(writers...), &slog.HandlerOptions{Level: slog.LevelInfo}))
	return logger, func() error {
		if file != nil {
			return file.Close()
		}
		return nil
	}, nil
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(body []byte) (int, error) {
	return w.ResponseWriter.Write(body)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
