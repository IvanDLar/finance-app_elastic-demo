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
)

func TestPaymentsSpanDoesNotRecordQueryOrBody(t *testing.T) {
	tel, err := telemetry.New(context.Background(), "privacy-test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = tel.Shutdown(ctx)
	}()
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	old := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	defer func() { otel.SetTracerProvider(old); _ = provider.Shutdown(context.Background()) }()
	a := &app{tel: tel}
	handler := a.safeHTTP("POST /v1/store/checkout", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	req := httptest.NewRequest("POST", "http://example.test/v1/store/checkout?user_id=sentinel-user&card=sentinel-card", strings.NewReader(`{"card":"sentinel-body"}`))
	req.Header.Set("X-Demo-User-ID", "sentinel-header")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != 204 {
		t.Fatalf("unexpected status %d", w.Code)
	}
	for _, span := range exporter.GetSpans() {
		data := fmt.Sprintf("%+v %+v %s", span.Attributes, span.Events, span.Name)
		for _, secret := range []string{"sentinel-user", "sentinel-card", "sentinel-body", "sentinel-header"} {
			if strings.Contains(data, secret) {
				t.Fatalf("sensitive data in span: %s", data)
			}
		}
	}
	if len(exporter.GetSpans()) == 0 {
		t.Fatal("no server span captured")
	}
}
