package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestDemoControlEmitsPaymentsServerSpans(t *testing.T) {
	oldProvider := otel.GetTracerProvider()
	oldPropagator := otel.GetTextMapPropagator()
	tel, err := telemetry.New(context.Background(), "payments")
	if err != nil {
		t.Fatal(err)
	}
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		otel.SetTracerProvider(oldProvider)
		otel.SetTextMapPropagator(oldPropagator)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = provider.Shutdown(ctx)
		_ = tel.Shutdown(ctx)
	})

	mux := http.NewServeMux()
	registerDemoRoutes(mux, tel, &paymentdemo.Simulation{})
	for _, tc := range []struct{ method, body string }{
		{http.MethodGet, ""},
		{http.MethodPost, `{"mode":"healthy"}`},
	} {
		exporter.Reset()
		req := httptest.NewRequest(tc.method, "/v1/store/checkout/demo", strings.NewReader(tc.body))
		req.Header.Set("Traceparent", "00-abcdef012345678989abcdef01234567-0123456789abcdef-01")
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code < 200 || res.Code >= 300 {
			t.Fatalf("%s returned HTTP %d: %s", tc.method, res.Code, res.Body)
		}
		spans := exporter.GetSpans()
		if len(spans) != 1 || spans[0].SpanKind != trace.SpanKindServer ||
			spans[0].Name != tc.method+" /v1/store/checkout/demo" ||
			spans[0].Parent.SpanID().String() != "0123456789abcdef" {
			t.Fatalf("expected one Payments server span under the gateway client span for %s", tc.method)
		}
	}
}
