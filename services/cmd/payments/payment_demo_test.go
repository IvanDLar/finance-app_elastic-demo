package main

import (
	"context"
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

	var charges atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		charges.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer provider.Close()
	// No database is attached, so the rehearsal cannot write checkout state.
	app := &app{tel: tel, client: provider.Client(), providerURL: provider.URL}
	msg := kafka.Message{
		Key:   []byte(paymentdemo.UserID),
		Value: []byte(fmt.Sprintf(`{"user_id":%q,"idempotency_key":%q,"items":[{"product_id":"theme-pack","quantity":1}]}`, paymentdemo.UserID, uuid.NewString())),
	}
	for _, mode := range []string{paymentdemo.Healthy, paymentdemo.Timeout, "invalid"} {
		msg.Headers = []kafka.Header{{Key: paymentdemo.Header, Value: []byte(mode)}}
		if !app.handleCheckoutRehearsal(context.Background(), msg) {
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
			strings.Contains(line, `"reason":"simulated_processing_timeout"`) {
			foundTimeout = true
			break
		}
	}
	if !foundTimeout {
		t.Fatal("simulated timeout did not emit a structured ERROR log")
	}
	if got := charges.Load(); got != 1 {
		t.Fatalf("mock provider calls = %d, want 1 for only the healthy probe", got)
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
