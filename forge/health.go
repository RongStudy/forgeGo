package forge

import "context"

// Probe reports a public-safe readiness result, without internal error text.
type Probe struct {
	Name     string `json:"name"`
	Ready    bool   `json:"ready"`
	Required bool   `json:"required"`
}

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

// Readiness evaluates active module probes with bounded caller contexts. Probe
// implementations must honor deadlines and tolerate concurrent Stop, as must
// other resource users. The report contains no addresses or error details.
func (a *App) Readiness(ctx context.Context) Health {
	if !a.acceptsTraffic() {
		return Health{}
	}
	result := Health{Ready: true}
	for _, e := range a.ordered {
		probe, ok := e.module.(HealthModule)
		if !ok {
			continue
		}
		c, cancel := context.WithTimeout(ctx, a.healthTimeout)
		err := probe.Check(c)
		passed := err == nil && c.Err() == nil
		cancel()
		required := probe.HealthRequired()
		result.Components = append(result.Components, Probe{Name: e.name, Ready: passed, Required: required})
		if required && !passed {
			result.Ready = false
		}
	}
	if ctx.Err() != nil || !a.acceptsTraffic() {
		result.Ready = false
	}
	return result
}

func (a *App) acceptsTraffic() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.state == StateRunning && a.failErr == nil && !a.shutdownRequested
}
