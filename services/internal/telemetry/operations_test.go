package telemetry

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestOperationErrorsCorrelateWithoutFinancialData(t *testing.T) {
	ctx := context.Background()
	reader := sdkmetric.NewManualReader()
	meters := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer meters.Shutdown(ctx)
	spans := tracetest.NewSpanRecorder()
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	defer tracer.Shutdown(ctx)
	old := otel.GetTracerProvider()
	otel.SetTracerProvider(tracer)
	defer otel.SetTracerProvider(old)
	var logs bytes.Buffer
	meter := meters.Meter("test")
	tel := &Service{Logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	tel.requests, _ = meter.Int64Counter("http.server.request.count")
	tel.duration, _ = meter.Float64Histogram("http.server.request.duration")
	tel.failures, _ = meter.Int64Counter("finance.operation.error.count")
	handler := tel.HTTPWithoutQuery("POST /api/transactions/query", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Error("unneeded query reached handler")
		}
		if r.Header.Get("X-Demo-User-ID") == "secret-account" {
			tel.OperationError(r.Context(), "transactions.query", "invalid_amount")
			w.WriteHeader(400)
		}
	}))
	for _, actor := range []string{"", "secret-account"} {
		req := httptest.NewRequest("POST", "http://local/api/transactions/query?payee=secret-payee", strings.NewReader(`{"search":"secret-description","min_amount":"9876.54"}`))
		req.Header.Set("X-Demo-User-ID", actor)
		handler.ServeHTTP(httptest.NewRecorder(), req)
	}
	var collected metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &collected); err != nil {
		t.Fatal(err)
	}
	got := spans.Ended()
	if len(got) != 2 || got[1].Status().Code != codes.Error {
		t.Fatalf("unexpected spans %v", got)
	}
	failed := got[1].SpanContext()
	for _, expected := range []string{failed.TraceID().String(), failed.SpanID().String(), "invalid_amount", "ERROR"} {
		if !strings.Contains(logs.String(), expected) {
			t.Errorf("missing %q from %s", expected, logs.String())
		}
	}
	seen := map[string]bool{}
	for _, scope := range collected.ScopeMetrics {
		for _, m := range scope.Metrics {
			seen[m.Name] = true
			if m.Name == "finance.operation.error.count" {
				points := m.Data.(metricdata.Sum[int64]).DataPoints
				if len(points) != 1 || points[0].Value != 1 || !strings.Contains(fmt.Sprint(points[0].Attributes), "invalid_amount") {
					t.Errorf("unexpected failures %+v", points)
				}
			}
		}
	}
	if len(seen) != 3 {
		t.Fatalf("missing metrics %v", seen)
	}
	exported := logs.String() + fmt.Sprint(collected)
	for _, span := range got {
		exported += fmt.Sprint(span.Attributes(), span.Events(), span.Status())
	}
	for _, secret := range []string{"secret-", "9876.54"} {
		if strings.Contains(exported, secret) {
			t.Fatalf("telemetry exposed %q", secret)
		}
	}
}
