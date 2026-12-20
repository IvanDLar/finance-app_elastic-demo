package paymentdemo

import (
	"github.com/example/finance-apm-demo/services/internal/httpx"
	"net/http"
	"sync"
	"time"
)

const (
	Stopped           = "stopped"
	HealthyMode       = "healthy"
	Degrading         = "degrading"
	SevereDegradation = "severe_degradation"

	Stage           = 5 * time.Minute
	fullRateBPS     = 10_000
	gradualStartBPS = 20
	severeMaxBPS    = 4_000
)

type Simulation struct {
	mu          sync.Mutex
	mode        string
	started     time.Time
	faultBudget int
}

type SimulationStatus struct {
	Mode            string     `json:"mode"`
	EndsAt          *time.Time `json:"ends_at,omitempty"`
	FailureBPS      int        `json:"failure_bps"`
	BrowserCheckout bool       `json:"browser_checkout,omitempty"`
}

func (s *Simulation) Status(now time.Time) SimulationStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked(now)
}

func (s *Simulation) statusLocked(now time.Time) SimulationStatus {
	var duration time.Duration
	switch s.mode {
	case HealthyMode:
		duration = 75 * time.Minute
	case Degrading:
		duration = 3 * Stage
	case SevereDegradation:
		duration = 2 * Stage
	default:
		return SimulationStatus{Mode: Stopped}
	}
	ends := s.started.Add(duration)
	if !now.Before(ends) {
		s.mode = Stopped
		return SimulationStatus{Mode: Stopped}
	}
	result := SimulationStatus{Mode: s.mode, EndsAt: &ends}
	elapsed := max(0, now.Sub(s.started))
	switch s.mode {
	case Degrading:
		// Target 0.20%, 0.40%, then 0.80% failures in five-minute stages.
		result.FailureBPS = gradualStartBPS << (elapsed / Stage)
	case SevereDegradation:
		result.FailureBPS = int(min(elapsed, Stage) * severeMaxBPS / Stage)
	}
	return result
}

func (s *Simulation) ChangeMode(w http.ResponseWriter, r *http.Request) {
	s.changeMode(w, r, false)
}

func (s *Simulation) ChangeBrowserMode(w http.ResponseWriter, r *http.Request) {
	s.changeMode(w, r, true)
}

func (s *Simulation) changeMode(w http.ResponseWriter, r *http.Request, browser bool) {
	var input struct {
		Mode string `json:"mode"`
	}
	if err := httpx.Decode(r, &input); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid demo mode")
		return
	}
	switch input.Mode {
	case Stopped, HealthyMode, Degrading, SevereDegradation:
	default:
		httpx.Error(w, http.StatusBadRequest, "invalid demo mode")
		return
	}
	now := time.Now()
	s.mu.Lock()
	status := s.statusLocked(now)
	if input.Mode != status.Mode {
		s.mode, s.started, s.faultBudget = input.Mode, now, 0
		if s.mode == Degrading {
			// Emit a probe failure on the first checkout, then space failures at the target rate.
			s.faultBudget = fullRateBPS - gradualStartBPS
		}
		status = s.statusLocked(now)
	}
	s.mu.Unlock()
	status.BrowserCheckout = browser
	httpx.JSON(w, http.StatusOK, status)
}

func (s *Simulation) NextCheckout(now time.Time) (running, fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := s.statusLocked(now)
	if status.Mode == Stopped {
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

// NewSimulationAt creates a rehearsal with a known start time.
func NewSimulationAt(mode string, started time.Time) *Simulation {
	return &Simulation{mode: mode, started: started}
}
func (s *Simulation) Started() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started
}
