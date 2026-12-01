package forge_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/toolkit/config"
)

func TestReadinessAfterStartContextCanceled(t *testing.T) {
	app, err := forge.New(forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Test))
	if err != nil {
		t.Fatal(err)
	}
	lifetime, cancel := context.WithCancel(t.Context())
	defer cancel()
	t.Cleanup(func() { _ = app.Shutdown(context.Background()) })
	if err := app.Start(lifetime); err != nil {
		t.Fatal(err)
	}
	if !app.Readiness(t.Context()).Ready {
		t.Fatal("running app is not ready")
	}
	cancel()
	if err := app.Wait(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait after lifetime cancellation: %v", err)
	}
	if app.Readiness(t.Context()).Ready {
		t.Fatal("app remains ready after its lifetime was canceled")
	}
}

type budgetProbe struct {
	name     string
	required bool
	check    func(context.Context) error
}

func (p budgetProbe) Name() string                           { return p.name }
func (p budgetProbe) DependsOn() []string                    { return nil }
func (p budgetProbe) Init(context.Context, *forge.App) error { return nil }
func (p budgetProbe) Start(context.Context) error            { return nil }
func (p budgetProbe) Stop(context.Context) error             { return nil }
func (p budgetProbe) HealthRequired() bool                   { return p.required }
func (p budgetProbe) Check(ctx context.Context) error        { return p.check(ctx) }

func TestReadinessPriorityAndBudget(t *testing.T) {
	for _, tc := range []struct {
		name          string
		secondTimeout bool
	}{
		{name: "optional timeout preserves readiness"},
		{name: "required timeout skips optional", secondTimeout: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			timeout := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
			var calls []string
			optional := budgetProbe{"optional", false, func(ctx context.Context) error {
				calls = append(calls, "optional")
				return timeout(ctx)
			}}
			first := budgetProbe{"first", true, func(context.Context) error {
				calls = append(calls, "first")
				return nil
			}}
			second := budgetProbe{"second", true, func(ctx context.Context) error {
				calls = append(calls, "second")
				if tc.secondTimeout {
					return timeout(ctx)
				}
				return nil
			}}
			app, err := forge.New(forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Test), forge.WithModules(optional, first, second), forge.WithOverrides(map[string]any{
				"app": map[string]any{"health_timeout": "5s", "health_total_timeout": "50ms"},
			}))
			if err != nil {
				t.Fatal(err)
			}
			if err := app.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = app.Shutdown(context.Background()) })
			start := time.Now()
			health := app.Readiness(t.Context())
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Fatalf("readiness exceeded its overall budget: %s", elapsed)
			}
			if len(health.Components) != 3 || health.Components[0].Name != "optional" || len(calls) < 2 || calls[0] != "first" || calls[1] != "second" {
				t.Fatalf("unexpected execution and result order: %v, %+v", calls, health)
			}
			if tc.secondTimeout {
				if health.Ready || len(calls) != 2 || health.Components[2].Status != forge.ProbeTimeout || health.Components[0].Status != forge.ProbeSkipped {
					t.Fatalf("unexpected required timeout result: %v, %+v", calls, health)
				}
			} else if !health.Ready || health.Components[0].Status != forge.ProbeTimeout || health.Components[0].DurationMS == 0 {
				t.Fatalf("unexpected optional timeout result: %+v", health)
			}
		})
	}
}
