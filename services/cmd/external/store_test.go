package main

import (
	"context"
	"fmt"
	"io"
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestStoreUserValidation(t *testing.T) {
	id := "00000000-0000-0000-0000-000000000001"
	for _, tc := range []struct {
		name            string
		status          int
		body            string
		want, wantError bool
	}{
		{"valid", 200, `[{"id":"00000000-0000-0000-0000-000000000001"}]`, true, false},
		{"unknown", 200, `[]`, false, false},
		{"users unavailable", 503, `{}`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &application{usersURL: "http://users", client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/v1/users" {
					t.Fatalf("unexpected URL: %s", r.URL)
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body)), Header: make(http.Header)}, nil
			})}}
			got, err := a.storeUserExists(httptest.NewRequest("POST", "/", nil), id)
			if got != tc.want || (err != nil) != tc.wantError {
				t.Fatalf("got exists=%v err=%v", got, err)
			}
		})
	}
}

func TestStoreSpanDoesNotRecordQueryOrBody(t *testing.T) {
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
	a := &application{tel: tel}
	handler := a.tel.HTTPWithoutQuery("POST /api/store/checkout", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	req := httptest.NewRequest("POST", "http://example.test/api/store/checkout?user_id=sentinel-user&card=sentinel-card", strings.NewReader(`{"card":"sentinel-body"}`))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != 204 {
		t.Fatalf("unexpected status %d", w.Code)
	}
	for _, span := range exporter.GetSpans() {
		data := fmt.Sprintf("%+v %+v %s", span.Attributes, span.Events, span.Name)
		for _, secret := range []string{"sentinel-user", "sentinel-card", "sentinel-body"} {
			if strings.Contains(data, secret) {
				t.Fatalf("sensitive data in span: %s", data)
			}
		}
	}
	if len(exporter.GetSpans()) == 0 {
		t.Fatal("no server span captured")
	}
}
