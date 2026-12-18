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
