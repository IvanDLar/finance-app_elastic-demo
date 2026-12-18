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
	msg := kafka.Message{
		Key:   []byte(paymentdemo.UserID),
		Value: []byte(fmt.Sprintf(`{"user_id":%q,"idempotency_key":%q,"items":[{"product_id":"theme-pack","quantity":1}]}`, paymentdemo.UserID, uuid.NewString())),
	}
	for _, test := range []struct {
		mode string
		want codes.Code
	}{
		{paymentdemo.Healthy, codes.Ok},
		{paymentdemo.Rejection, codes.Error},
		{paymentdemo.LegacyProviderFailure, codes.Error},
		{paymentdemo.LegacyTimeout, codes.Error},
		{"invalid", codes.Error},
	} {
		ctx, span := tracer.Start(context.Background(), "payments.process")
		msg.Headers = []kafka.Header{{Key: paymentdemo.Header, Value: []byte(test.mode)}}
		handled := app.handleCheckoutRehearsal(ctx, msg)
		span.End()
		if !handled {
			t.Fatalf("rehearsal %q escaped into checkout", test.mode)
		}
		ended := recorder.Ended()
		if status := ended[len(ended)-1].Status().Code; status != test.want {
			t.Fatalf("Payments span for %q has status %v, want %v", test.mode, status, test.want)
		}
	}
	logs, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var foundRejection bool
	for _, line := range strings.Split(string(logs), "\n") {
		if strings.Contains(line, `"level":"ERROR"`) &&
			strings.Contains(line, `"msg":"synthetic checkout failed"`) &&
			strings.Contains(line, `"reason":"simulated_payment_rejection"`) {
			foundRejection = true
			break
		}
	}
	if !foundRejection {
		t.Fatal("Payments rejection did not emit a structured ERROR log")
	}
	if got := charges.Load(); got != 4 {
		t.Fatalf("mock provider calls = %d, want 4 for the healthy and rejected probes", got)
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

func TestOrdinaryCheckoutCannotSelectRehearsalRejection(t *testing.T) {
	input := checkoutInput{UserID: uuid.NewString(), IdempotencyKey: uuid.NewString(), Simulate: paymentdemo.Rejection}
	if _, err := validate(&input); err == nil || err.Error() != "invalid mock outcome" {
		t.Fatalf("want invalid mock outcome, got %v", err)
	}
}
