package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
)

func TestMockProvider(t *testing.T) {
	logPath := t.TempDir() + "/mock-stripe.json"
	t.Setenv("LOG_PATH", logPath)
	tel, err := telemetry.New(context.Background(), "mock-stripe")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_ = tel.Shutdown(ctx)
	})
	handler := tel.HTTP("POST /mock-stripe", mockStripe(tel))

	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	for _, test := range []struct {
		body   string
		status int
	}{
		{`{"simulate":"success"}`, http.StatusOK},
		{`{"simulate":"decline"}`, http.StatusPaymentRequired},
		{`{"simulate":"` + paymentdemo.ProviderUnavailable + `"}`, http.StatusServiceUnavailable},
		{`{"simulate":"success","card_number":"4111111111111111"}`, http.StatusBadRequest},
	} {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/mock-stripe", strings.NewReader(test.body))
		req.Header.Set("traceparent", "00-"+traceID+"-00f067aa0ba902b7-01")
		handler.ServeHTTP(recorder, req)
		if recorder.Code != test.status || strings.Contains(recorder.Body.String(), "411111") {
			t.Fatalf("status %d, response %q", recorder.Code, recorder.Body.String())
		}
	}

	logs, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(logs), "\n") {
		if strings.Contains(line, `"level":"ERROR"`) &&
			strings.Contains(line, `"reason":"simulated_provider_unavailable"`) &&
			strings.Contains(line, `"trace_id":"`+traceID+`"`) {
			return
		}
	}
	t.Fatal("provider rejection did not emit a trace-correlated ERROR log")
}
