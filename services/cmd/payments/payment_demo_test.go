package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestCheckoutRehearsalStaysOutOfOrderProcessing(t *testing.T) {
	logPath := t.TempDir() + "/payments.json"
	t.Setenv("LOG_PATH", logPath)
	tel, err := telemetry.New(context.Background(), "payments")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_ = tel.Shutdown(ctx)
	})

	recorder := tracetest.NewSpanRecorder()
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)).Tracer("payments")
	tel.Tracer = tracer
	var charges atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		charges.Add(1)
		if r.Header.Get("traceparent") == "" {
			t.Error("provider request did not propagate the checkout trace")
		}
		var input struct {
			Simulate string `json:"simulate"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Errorf("decode provider request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if input.Simulate != "success" {
			t.Errorf("unexpected provider simulation %q", input.Simulate)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer provider.Close()
	// No database is attached, so the rehearsal cannot write checkout state.
	app := &app{tel: tel, client: tel.Client(), providerURL: provider.URL}
	msg := kafka.Message{Key: []byte(paymentdemo.UserID)}
	for _, test := range []struct {
		mode, country string
		want          codes.Code
		providerCalls int32
	}{
		{paymentdemo.Healthy, "US", codes.Ok, 1},
		{paymentdemo.MappingRegression, "US", codes.Error, 0},
		{paymentdemo.MappingRegression, "CA", codes.Ok, 1},
		{paymentdemo.LegacyRejection, "", codes.Error, 0},
		{paymentdemo.LegacyProviderFailure, "", codes.Error, 0},
		{paymentdemo.LegacyTimeout, "", codes.Error, 0},
		{"invalid", "US", codes.Error, 0},
	} {
		ctx, span := tracer.Start(context.Background(), "payments.process")
		msg.Value = []byte(fmt.Sprintf(`{"user_id":%q,"idempotency_key":%q,"items":[{"product_id":"theme-pack","quantity":1}],"billing_country":%q}`,
			paymentdemo.UserID, uuid.NewString(), test.country))
		msg.Headers = []kafka.Header{{Key: paymentdemo.Header, Value: []byte(test.mode)}}
		before := charges.Load()
		handled := app.handleCheckoutRehearsal(ctx, msg)
		span.End()
		if !handled {
			t.Fatalf("rehearsal %q escaped into checkout", test.mode)
		}
		if calls := charges.Load() - before; calls != test.providerCalls {
			t.Fatalf("provider calls for %q (%s) = %d, want %d", test.mode, test.country, calls, test.providerCalls)
		}
		ended := recorder.Ended()
		if status := ended[len(ended)-1].Status().Code; status != test.want {
			t.Fatalf("Payments span for %q (%s) has status %v, want %v", test.mode, test.country, status, test.want)
		}
		if test.mode == paymentdemo.MappingRegression && test.country == "US" {
			mapping := ended[len(ended)-2]
			if mapping.Name() != "payments.map_request" || mapping.Status().Code != codes.Error ||
				mapping.Parent().SpanID() != span.SpanContext().SpanID() {
				t.Fatalf("expected a failed mapping span directly under payments.process, got %q (%v)", mapping.Name(), mapping.Status())
			}
			foundStack := false
			for _, event := range mapping.Events() {
				if event.Name != "exception" {
					continue
				}
				for _, attr := range event.Attributes {
					if attr.Key == "exception.stacktrace" && strings.Contains(attr.Value.AsString(), "mapRehearsalPayment") {
						foundStack = true
					}
				}
			}
			if !foundStack {
				t.Fatal("mapping span exception is missing the mapper stack")
			}
			attrs := make(map[string]string)
			for _, attr := range mapping.Attributes() {
				attrs[string(attr.Key)] = attr.Value.AsString()
			}
			if attrs["coinleaf.payment.billing_country"] != "US" || attrs["coinleaf.payment.mapped_billing_country"] != "USA" {
				t.Fatalf("mapping span should explain the country mismatch, got %v", attrs)
			}
		}
	}
	// Browser checkouts use the current server-side ramp ahead of the provider.
	app.demo = paymentdemo.NewSimulationAt(paymentdemo.SevereDegradation, time.Now().Add(-paymentdemo.Stage))
	msg.Headers = []kafka.Header{{Key: paymentdemo.Header, Value: []byte(paymentdemo.BrowserCheckout)}}
	msg.Value = []byte(fmt.Sprintf(`{"user_id":%q,"idempotency_key":%q,"items":[{"product_id":"theme-pack","quantity":1}],"billing_country":"US"}`,
		paymentdemo.UserID, uuid.NewString()))
	before := charges.Load()
	var failures int
	for i := 0; i < 5; i++ {
		ctx, span := tracer.Start(context.Background(), "payments.process")
		if !app.handleCheckoutRehearsal(ctx, msg) {
			t.Fatal("browser demo reached normal order processing")
		}
		span.End()
		ended := recorder.Ended()
		if ended[len(ended)-1].Status().Code == codes.Error {
			failures++
		}
	}
	if failures != 2 || charges.Load()-before != 3 {
		t.Fatalf("at peak ramp got %d failures and %d provider calls", failures, charges.Load()-before)
	}
	app.demo = &paymentdemo.Simulation{}
	before = charges.Load()
	ctx, span := tracer.Start(context.Background(), "payments.process")
	if !app.handleCheckoutRehearsal(ctx, msg) || charges.Load() != before {
		t.Fatal("a queued browser demo was processed after stopping traffic")
	}
	span.End()

	logs, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var foundRejection bool
	for _, line := range strings.Split(string(logs), "\n") {
		if strings.Contains(line, `"level":"ERROR"`) &&
			strings.Contains(line, `"msg":"checkout processing failed"`) &&
			strings.Contains(line, `"reason":"billing_country_mapping_error"`) &&
			strings.Contains(line, `"exception.stacktrace":`) &&
			strings.Contains(line, "mapRehearsalPayment") {
			foundRejection = true
			break
		}
	}
	if !foundRejection {
		t.Fatal("Payments mapping failure did not emit a structured ERROR log")
	}
	msg.Headers = nil
	if !app.handleCheckoutRehearsal(context.Background(), msg) {
		t.Fatal("synthetic checkout without a marker escaped into checkout")
	}
	msg.Key = []byte(uuid.NewString())
	if app.handleCheckoutRehearsal(context.Background(), msg) {
		t.Fatal("ordinary messages should route to checkout")
	}
}

func TestOrdinaryCheckoutCannotSelectRehearsalMappingRegression(t *testing.T) {
	input := checkoutInput{UserID: uuid.NewString(), IdempotencyKey: uuid.NewString(), Simulate: paymentdemo.MappingRegression}
	if _, err := validate(&input); err == nil || err.Error() != "invalid mock outcome" {
		t.Fatalf("want invalid mock outcome, got %v", err)
	}
}
