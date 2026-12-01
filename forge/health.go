package forge

import (
	"context"
	"errors"
	"time"
)

// Probe reports a public-safe readiness result, without internal error text.
type Probe struct {
	Name       string      `json:"name"`
	Ready      bool        `json:"ready"`
	Required   bool        `json:"required"`
	DurationMS int64       `json:"duration_ms"`
	Status     ProbeStatus `json:"status"`
}

// ProbeStatus classifies a readiness check without exposing internal errors.
type ProbeStatus string

const (
	ProbePassed   ProbeStatus = "ok"       // The check succeeded.
	ProbeFailed   ProbeStatus = "failed"   // The check reported a failure.
	ProbeTimeout  ProbeStatus = "timeout"  // A deadline expired during the check.
	ProbeCanceled ProbeStatus = "canceled" // The caller canceled a running check.
	ProbeSkipped  ProbeStatus = "skipped"  // The overall budget ended before the check began.
)

// Health reports aggregate readiness and component results.
type Health struct {
	Ready      bool    `json:"ready"`
	Components []Probe `json:"components,omitempty"`
}

// Live reports process-level availability independently of external resources.
// It is true from the start of module initialization until shutdown completes:
// the HTTP listener can accept probes while later modules are still starting, and
// a slow startup must not look like a dead process to a liveness probe.
// Readiness, not liveness, reports whether the app accepts traffic.
func (a *App) Live() bool {
	switch a.State() {
	case StateInitializing, StateInitialized, StateRunning, StateStopping:
		return true
	}
	return false
}

// Readiness checks required modules first and optional modules with any
// remaining budget. Probe implementations must honor Context and tolerate
// concurrent Stop. The report contains no addresses or error details.
func (a *App) Readiness(ctx context.Context) Health {
	if !a.acceptsTraffic() {
		return Health{}
	}
	budget, cancelBudget := context.WithTimeout(ctx, a.healthTotalTimeout)
	defer cancelBudget()
	result := Health{Ready: true}
	var probes []HealthModule
	for _, e := range a.ordered {
		if probe, ok := e.module.(HealthModule); ok {
			probes = append(probes, probe)
			result.Components = append(result.Components, Probe{Name: e.name, Required: probe.HealthRequired(), Status: ProbeSkipped})
		}
	}
	// Run required checks first while preserving component order in the report.
	for _, required := range []bool{true, false} {
		for i, check := range probes {
			probe := &result.Components[i]
			if probe.Required != required {
				continue
			}
			a.runProbe(budget, check, probe)
			if required && !probe.Ready {
				result.Ready = false
			}
		}
	}
	if ctx.Err() != nil || !a.acceptsTraffic() {
		result.Ready = false
	}
	return result
}

func (a *App) runProbe(budget context.Context, check HealthModule, probe *Probe) {
	if budget.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(budget, a.healthTimeout)
	defer cancel()
	start := time.Now()
	err := check.Check(ctx)
	probe.DurationMS = time.Since(start).Milliseconds()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		probe.Status = ProbeTimeout
	case errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled):
		probe.Status = ProbeCanceled
	case err == nil:
		probe.Ready, probe.Status = true, ProbePassed
	default:
		probe.Status = ProbeFailed
	}
}

func (a *App) acceptsTraffic() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.state == StateRunning && a.run.Err() == nil && a.failErr == nil && !a.shutdownRequested
}
