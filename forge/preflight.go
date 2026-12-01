package forge

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/RongStudy/forgeGo/toolkit/config"
)

// ConfigReport contains only configuration and module metadata, never values.
type ConfigReport struct {
	Environment config.Environment `json:"environment"`
	Modules     []ModuleStatus     `json:"modules"`
	StartOrder  []string           `json:"start_order"`
	Keys        []ConfigKeySource  `json:"keys"`
}

// ModuleStatus records whether a registered module will be started.
type ModuleStatus struct {
	Name    string `json:"name"`
	Section string `json:"section,omitempty"`
	Enabled bool   `json:"enabled"`
}

// ConfigKeySource reports the winning layer for a present key.
type ConfigKeySource struct {
	Key     string `json:"key"`
	Present bool   `json:"present"`
	Source  string `json:"source,omitempty"`
}

// Preflight runs offline config and dependency validation, plus any enabled
// module's Preflight check. It reports module status and configuration sources.
func Preflight(ctx context.Context, keys []string, opts ...Option) (ConfigReport, error) {
	app, err := NewContext(ctx, opts...)
	if err != nil {
		return ConfigReport{}, err
	}
	for _, entry := range app.ordered {
		if err := ctx.Err(); err != nil {
			return ConfigReport{}, err
		}
		if check, ok := entry.module.(PreflightModule); ok {
			if err := check.Preflight(ctx, app); err != nil {
				return ConfigReport{}, fmt.Errorf("preflight %s: %w", entry.name, err)
			}
		}
	}
	snapshot := app.Config()
	report := ConfigReport{
		Environment: snapshot.Environment(),
		Modules:     make([]ModuleStatus, 0, len(app.byName)),
		StartOrder:  make([]string, 0, len(app.ordered)),
		Keys:        make([]ConfigKeySource, 0, len(keys)),
	}
	for _, entry := range app.byName {
		report.Modules = append(report.Modules, ModuleStatus{Name: entry.name, Section: entry.spec.Section, Enabled: entry.enabled})
	}
	slices.SortFunc(report.Modules, func(a, b ModuleStatus) int {
		return cmp.Compare(a.Name, b.Name)
	})
	for _, entry := range app.ordered {
		report.StartOrder = append(report.StartOrder, entry.name)
	}
	for _, key := range keys {
		_, present := snapshot.Value(key)
		item := ConfigKeySource{Key: key, Present: present}
		if present {
			item.Source = snapshot.Source(key)
		}
		report.Keys = append(report.Keys, item)
	}
	return report, nil
}
