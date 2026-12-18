package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/finance-apm-demo/services/internal/telemetry"
	"github.com/segmentio/kafka-go"
)

func TestGradualDegradationAndExpiry(t *testing.T) {
	start := time.Now()
	demo := &simulation{mode: degrading, started: start}
	for phase, want := range []int{2, 4, 8} {
		now := start.Add(time.Duration(phase) * stage)
		failures := 0
		for request := 0; request < 1000; request++ {
			running, fail := demo.nextQuote(now)
			if !running {
				t.Fatal("traffic stopped before the end of the run")
			}
			if fail {
				failures++
			}
		}
		if failures != want {
			t.Fatalf("stage %d had %d failures, want %d", phase+1, failures, want)
		}
	}
	if running, _ := demo.nextQuote(start.Add(3 * stage)); running {
		t.Fatal("degraded traffic kept running after expiry")
	}
}

func TestHealthyModeClearsFaultsAndRetriesKeepDeadline(t *testing.T) {
	demo := &simulation{mode: degrading, started: time.Now(), faultBudget: 9999}
	switchToHealthy := func() {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/api/pricing/demo", strings.NewReader(`{"mode":"healthy"}`))
		recorder := httptest.NewRecorder()
		demo.changeMode(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("healthy request returned %d", recorder.Code)
		}
	}
	switchToHealthy()
	if demo.faultBudget != 0 || demo.mode != healthy {
		t.Fatal("recovery did not reset pending faults")
	}
	start := demo.started
	switchToHealthy()
	if demo.started != start {
		t.Fatal("same-mode retry extended the run")
	}
}

func TestQuoteSkipsKafkaOnlyForInjectedFailure(t *testing.T) {
	t.Setenv("LOG_PATH", t.TempDir()+"/pricing.json")
	tel, err := telemetry.New(context.Background(), "pricing")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
		defer cancel()
		_ = tel.Shutdown(ctx)
	})
	published := 0
	handler := quoteHandler(tel, "kafka:9092", func(_ context.Context, messages ...kafka.Message) error {
		published += len(messages)
		return nil
	})
	for _, test := range []struct {
		fault string
		code  int
	}{
		{"", http.StatusOK},
		{"timeout", http.StatusServiceUnavailable},
		{"", http.StatusOK},
	} {
		request := httptest.NewRequest(http.MethodGet, quoteRoute, nil)
		request.Header.Set("X-Pricing-Demo-Fault", test.fault)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != test.code {
			t.Fatalf("fault %q returned %d, want %d", test.fault, recorder.Code, test.code)
		}
	}
	if published != 2 {
		t.Fatalf("published %d messages, want 2", published)
	}
}
