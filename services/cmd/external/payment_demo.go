package main

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/google/uuid"
)

const (
	stopped           = "stopped"
	healthy           = "healthy"
	degrading         = "degrading"
	severeDegradation = "severe_degradation"

	stage           = 5 * time.Minute
	fullRateBPS     = 10_000
	gradualStartBPS = 20
	severeMaxBPS    = 4_000
)

type simulation struct {
	mu          sync.Mutex
	mode        string
	started     time.Time
	faultBudget int
}

type simulationStatus struct {
	Mode       string     `json:"mode"`
	EndsAt     *time.Time `json:"ends_at,omitempty"`
	FailureBPS int        `json:"failure_bps"`
}

func (s *simulation) status(now time.Time) simulationStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked(now)
}

func (s *simulation) statusLocked(now time.Time) simulationStatus {
	var duration time.Duration
	switch s.mode {
	case healthy:
		duration = 75 * time.Minute
	case degrading:
		duration = 3 * stage
	case severeDegradation:
		duration = 2 * stage
	default:
		return simulationStatus{Mode: stopped}
	}
	ends := s.started.Add(duration)
	if !now.Before(ends) {
		s.mode = stopped
		return simulationStatus{Mode: stopped}
	}
	result := simulationStatus{Mode: s.mode, EndsAt: &ends}
	elapsed := max(0, now.Sub(s.started))
	switch s.mode {
	case degrading:
		// Target 0.20%, 0.40%, then 0.80% failures in five-minute stages.
		result.FailureBPS = gradualStartBPS << (elapsed / stage)
	case severeDegradation:
		result.FailureBPS = int(min(elapsed, stage) * severeMaxBPS / stage)
	}
	return result
}

func (s *simulation) changeMode(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Mode string `json:"mode"`
	}
	if err := httpx.Decode(r, &input); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid demo mode")
		return
	}
	switch input.Mode {
	case stopped, healthy, degrading, severeDegradation:
	default:
		httpx.Error(w, http.StatusBadRequest, "invalid demo mode")
		return
	}
	now := time.Now()
	s.mu.Lock()
	status := s.statusLocked(now)
	if input.Mode != status.Mode {
		s.mode, s.started, s.faultBudget = input.Mode, now, 0
		if s.mode == degrading {
			// Emit a probe failure on the first checkout, then space failures at the target rate.
			s.faultBudget = fullRateBPS - gradualStartBPS
		}
		status = s.statusLocked(now)
	}
	s.mu.Unlock()
	httpx.JSON(w, http.StatusOK, status)
}

func (s *simulation) nextCheckout(now time.Time) (running, fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := s.statusLocked(now)
	if status.Mode == stopped {
		return false, false
	}
	// Space failures across requests instead of randomly clustering them.
	s.faultBudget += status.FailureBPS
	if s.faultBudget >= fullRateBPS {
		s.faultBudget -= fullRateBPS
		return true, true
	}
	return true, false
}

func (s *simulation) run(ctx context.Context, app *application) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			running, fail := s.nextCheckout(time.Now())
			if !running {
				continue
			}
			mode := paymentdemo.Healthy
			if fail {
				mode = paymentdemo.MappingRegression
			}
			body, _ := json.Marshal(struct {
				checkoutRequest
				BillingCountry string `json:"billing_country"`
			}{
				checkoutRequest: checkoutRequest{
					UserID: paymentdemo.UserID, IdempotencyKey: uuid.NewString(), Simulate: "success",
					Items: []storeItem{{ProductID: "theme-pack", Quantity: 1}},
				},
				BillingCountry: paymentdemo.BillingCountryUS,
			})
			_ = app.publishPayment(ctx, paymentdemo.UserID, body, mode)
		}
	}
}
