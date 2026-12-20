package main

import (
	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGradualDegradationAndExpiry(t *testing.T) {
	start := time.Now()
	demo := paymentdemo.NewSimulationAt(paymentdemo.Degrading, start)
	for phase, want := range []int{2, 4, 8} {
		now := start.Add(time.Duration(phase) * paymentdemo.Stage)
		failures := 0
		for request := 0; request < 1000; request++ {
			running, fail := demo.NextCheckout(now)
			if !running {
				t.Fatal("traffic stopped before the end of the run")
			}
			if fail {
				failures++
			}
		}
		if failures != want {
			t.Fatalf("paymentdemo.Stage %d had %d failures, want %d", phase+1, failures, want)
		}
	}
	if running, _ := demo.NextCheckout(start.Add(3 * paymentdemo.Stage)); running {
		t.Fatal("degraded traffic kept running after expiry")
	}
}

func TestHealthyModeClearsFaultsAndRetriesKeepDeadline(t *testing.T) {
	demo := paymentdemo.NewSimulationAt(paymentdemo.Degrading, time.Now())
	switchToHealthy := func() {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/api/store/checkout/demo", strings.NewReader(`{"mode":"healthy"}`))
		recorder := httptest.NewRecorder()
		demo.ChangeMode(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("healthy request returned %d", recorder.Code)
		}
	}
	switchToHealthy()
	if demo.Status(time.Now()).Mode != paymentdemo.HealthyMode {
		t.Fatal("recovery did not reset pending faults")
	}
	start := demo.Started()
	switchToHealthy()
	if demo.Started() != start {
		t.Fatal("same-mode retry extended the run")
	}
}

func TestGradualDegradationReportsFirstFailurePromptly(t *testing.T) {
	demo := &paymentdemo.Simulation{}
	request := httptest.NewRequest(http.MethodPost, "/api/store/checkout/demo", strings.NewReader(`{"mode":"degrading"}`))
	recorder := httptest.NewRecorder()
	demo.ChangeMode(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("gradual degradation returned %d", recorder.Code)
	}
	if running, fail := demo.NextCheckout(demo.Started()); !running || !fail {
		t.Fatalf("first checkout: running = %t, failed = %t", running, fail)
	}
	if running, fail := demo.NextCheckout(demo.Started()); !running || fail {
		t.Fatalf("second checkout: running = %t, failed = %t", running, fail)
	}
}

func TestSevereDegradationRampsHoldsAndExpires(t *testing.T) {
	demo := &paymentdemo.Simulation{}
	request := httptest.NewRequest(http.MethodPost, "/api/store/checkout/demo", strings.NewReader(`{"mode":"severe_degradation"}`))
	recorder := httptest.NewRecorder()
	demo.ChangeMode(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("severe degradation returned %d", recorder.Code)
	}

	for _, test := range []struct {
		elapsed time.Duration
		wantBPS int
	}{
		{0, 0},
		{time.Minute, 800},
		{2*time.Minute + 30*time.Second, 2000},
		{5 * time.Minute, 4000},
		{9 * time.Minute, 4000},
	} {
		status := demo.Status(demo.Started().Add(test.elapsed))
		if status.Mode != paymentdemo.SevereDegradation || status.FailureBPS != test.wantBPS {
			t.Fatalf("at %v: got %s with %d bps, want %d bps", test.elapsed, status.Mode, status.FailureBPS, test.wantBPS)
		}
	}

	failures := 0
	for request := 0; request < 100; request++ {
		running, fail := demo.NextCheckout(demo.Started().Add(paymentdemo.Stage))
		if !running {
			t.Fatal("severe traffic stopped before the end of the run")
		}
		if fail {
			failures++
		}
	}
	if failures != 40 {
		t.Fatalf("at peak: got %d failures per 100 checkouts, want 40", failures)
	}
	if running, _ := demo.NextCheckout(demo.Started().Add(2 * paymentdemo.Stage)); running {
		t.Fatal("severe traffic kept running after expiry")
	}
}
