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

	ctx, span := tel.StartSpan(context.Background(), "payments.process")
	defer span.End()
	var charges, rejections atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		charges.Add(1)
		if !strings.Contains(r.Header.Get("traceparent"), span.SpanContext().TraceID().String()) {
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
		if input.Simulate == paymentdemo.ProviderUnavailable {
			rejections.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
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
	for _, mode := range []string{paymentdemo.Healthy, paymentdemo.ProviderFailure, paymentdemo.LegacyTimeout, "invalid"} {
		msg.Headers = []kafka.Header{{Key: paymentdemo.Header, Value: []byte(mode)}}
		if !app.handleCheckoutRehearsal(ctx, msg) {
			t.Fatalf("rehearsal %q escaped into checkout", mode)
		}
	}
	logs, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var foundTimeout bool
	for _, line := range strings.Split(string(logs), "\n") {
		if strings.Contains(line, `"level":"ERROR"`) &&
			strings.Contains(line, `"msg":"synthetic checkout failed"`) &&
			strings.Contains(line, `"reason":"mock_provider_failure"`) {
			foundTimeout = true
			break
		}
	}
	if !foundTimeout {
		t.Fatal("provider rejection did not emit a structured ERROR log")
	}
	if got := charges.Load(); got != 3 {
		t.Fatalf("mock provider calls = %d, want 3 for the healthy and failing probes", got)
	}
	if got := rejections.Load(); got != 2 {
		t.Fatalf("mock provider rejections = %d, want 2 including the legacy marker", got)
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

func TestOrdinaryCheckoutCannotSelectRehearsalProviderFailure(t *testing.T) {
	input := checkoutInput{UserID: uuid.NewString(), IdempotencyKey: uuid.NewString(), Simulate: paymentdemo.ProviderUnavailable}
	if _, err := validate(&input); err == nil || err.Error() != "invalid mock outcome" {
		t.Fatalf("want invalid mock outcome, got %v", err)
	}
}
