package main

import (
	"context"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
)

const (
	stopped   = "stopped"
	healthy   = "healthy"
	degrading = "degrading"
	stage     = 5 * time.Minute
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
	default:
		return simulationStatus{Mode: stopped}
	}
	ends := s.started.Add(duration)
	if !now.Before(ends) {
		s.mode = stopped
		return simulationStatus{Mode: stopped}
	}
	result := simulationStatus{Mode: s.mode, EndsAt: &ends}
	if s.mode == degrading {
		// Target 0.20%, 0.40%, then 0.80% failures in five-minute stages.
		elapsed := max(0, now.Sub(s.started))
		result.FailureBPS = 20 << (elapsed / stage)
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
	case stopped, healthy, degrading:
	default:
		httpx.Error(w, http.StatusBadRequest, "invalid demo mode")
		return
	}
	now := time.Now()
	s.mu.Lock()
	status := s.statusLocked(now)
	if input.Mode != status.Mode {
		s.mode, s.started, s.faultBudget = input.Mode, now, 0
		status = s.statusLocked(now)
	}
	s.mu.Unlock()
	httpx.JSON(w, http.StatusOK, status)
}

func (s *simulation) nextQuote(now time.Time) (running, fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := s.statusLocked(now)
	if status.Mode == stopped {
		return false, false
	}
	// Space failures across requests instead of randomly clustering them.
	s.faultBudget += status.FailureBPS
	if s.faultBudget >= 10000 {
		s.faultBudget -= 10000
		return true, true
	}
	return true, false
}

func (s *simulation) run(ctx context.Context, client *http.Client, quoteURL string) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			running, fail := s.nextQuote(time.Now())
			if !running {
				continue
			}
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, quoteURL, nil)
			if err != nil {
				return
			}
			if fail {
				request.Header.Set("X-Pricing-Demo-Fault", "timeout")
			}
			response, err := client.Do(request)
			if err == nil {
				_, _ = io.Copy(io.Discard, response.Body)
				_ = response.Body.Close()
			}
		}
	}
}
