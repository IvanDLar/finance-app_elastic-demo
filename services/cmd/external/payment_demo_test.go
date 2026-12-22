package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGradualDegradationAndExpiry(t *testing.T) {
	start := time.Now()
	demo := &simulation{mode: degrading, started: start}
	for phase, want := range []int{2, 4, 8} {
		now := start.Add(time.Duration(phase) * stage)
		failures := 0
		for request := 0; request < 1000; request++ {
			running, fail := demo.nextCheckout(now)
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
	if running, _ := demo.nextCheckout(start.Add(3 * stage)); running {
		t.Fatal("degraded traffic kept running after expiry")
	}
}

func TestHealthyModeClearsFaultsAndRetriesKeepDeadline(t *testing.T) {
	demo := &simulation{mode: degrading, started: time.Now(), faultBudget: 9999}
	switchToHealthy := func() {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/api/store/checkout/demo", strings.NewReader(`{"mode":"healthy"}`))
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

func TestGradualDegradationReportsFirstFailurePromptly(t *testing.T) {
	demo := &simulation{}
	request := httptest.NewRequest(http.MethodPost, "/api/store/checkout/demo", strings.NewReader(`{"mode":"degrading"}`))
	recorder := httptest.NewRecorder()
	demo.changeMode(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("gradual degradation returned %d", recorder.Code)
	}
	if running, fail := demo.nextCheckout(demo.started); !running || !fail {
		t.Fatalf("first checkout: running = %t, failed = %t", running, fail)
	}
	if running, fail := demo.nextCheckout(demo.started); !running || fail {
		t.Fatalf("second checkout: running = %t, failed = %t", running, fail)
	}
}

func TestSevereDegradationRampsHoldsAndExpires(t *testing.T) {
	demo := &simulation{}
	request := httptest.NewRequest(http.MethodPost, "/api/store/checkout/demo", strings.NewReader(`{"mode":"severe_degradation"}`))
	recorder := httptest.NewRecorder()
	demo.changeMode(recorder, request)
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
		status := demo.status(demo.started.Add(test.elapsed))
		if status.Mode != severeDegradation || status.FailureBPS != test.wantBPS {
			t.Fatalf("at %v: got %s with %d bps, want %d bps", test.elapsed, status.Mode, status.FailureBPS, test.wantBPS)
		}
	}

	failures := 0
	for request := 0; request < 100; request++ {
		running, fail := demo.nextCheckout(demo.started.Add(stage))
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
	if running, _ := demo.nextCheckout(demo.started.Add(2 * stage)); running {
		t.Fatal("severe traffic kept running after expiry")
	}
}
