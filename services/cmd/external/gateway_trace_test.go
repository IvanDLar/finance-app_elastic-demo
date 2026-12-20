package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/finance-apm-demo/services/internal/telemetry"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestGatewayPreservesBrowserParentThroughAccountResolution(t *testing.T) {
	t.Setenv("COINLEAF_COGNITO_ISSUER", "https://issuer.example.test")
	t.Setenv("COINLEAF_ADMIN_EMAIL", "")
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/account/resolve" || r.Header.Get("traceparent") == "" {
			http.Error(w, "missing account trace", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"id":"00000000-0000-0000-0000-000000000001","email":"user@example.test"}`)
	}))
	defer identity.Close()

	oldProvider := otel.GetTracerProvider()
	oldPropagator := otel.GetTextMapPropagator()
	tel, err := telemetry.New(context.Background(), "gateway-trace-test")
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

	app := &application{usersURL: identity.URL, client: tel.Client(), tel: tel}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/transactions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "private-item" || r.URL.Query().Get("token") != "private-query" {
			t.Errorf("handler lost its real path or query")
		}
		w.WriteHeader(http.StatusOK)
	})
	handler := app.gatewayHandler(mux)

	for _, tc := range []struct{ url, operation string }{
		{"/api/me", "GET /api/me"},
		{"/api/transactions/private-item?token=private-query", "GET /api/transactions/{id}"},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			exporter.Reset()
			req := httptest.NewRequest(http.MethodGet, tc.url, nil)
			req.Header.Set("Traceparent", "00-abcdef012345678989abcdef01234567-0123456789abcdef-01")
			req.Header.Set("X-Auth-Request-User", "cognito-user")
			req.Header.Set("X-Auth-Request-Email", "user@example.test")
			result := httptest.NewRecorder()
			handler.ServeHTTP(result, req)
			if result.Code != http.StatusOK {
				t.Fatalf("got HTTP %d", result.Code)
			}

			var gateway, lookup tracetest.SpanStub
			count := 0
			for _, span := range exporter.GetSpans() {
				switch span.SpanKind {
				case trace.SpanKindServer:
					gateway = span
					count++
				case trace.SpanKindClient:
					lookup = span
				}
				if strings.Contains(fmt.Sprint(span.Name, span.Attributes), "private-") {
					t.Fatal("private path value or query leaked into telemetry")
				}
			}
			if count != 1 || gateway.Name != tc.operation || gateway.Parent.SpanID().String() != "0123456789abcdef" {
				t.Fatalf("expected one gateway transaction under the browser span, got %d %q %s", count, gateway.Name, gateway.Parent.SpanID())
			}
			if !lookup.SpanContext.IsValid() || lookup.Parent.SpanID() != gateway.SpanContext.SpanID() ||
				lookup.SpanContext.TraceID() != gateway.SpanContext.TraceID() {
				t.Fatal("account resolution is missing from the gateway transaction")
			}
		})
	}
}
