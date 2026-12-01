// Package demo provides small shared example application entrypoints.
package demo

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/RongStudy/forgeGo/forge"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
)

// New assembles the selected example profile with only the supplied adapters.
func New(root string, extra []forge.Module, opts ...forge.Option) (*forge.App, error) {
	return forge.New(append(options(root, extra), opts...)...)
}

func options(root string, extra []forge.Module) []forge.Option {
	modules := []forge.Module{logmodule.New()}
	modules = append(modules, extra...)
	return []forge.Option{forge.WithConfigDir(root), forge.WithModules(modules...)}
}

// Main parses the business app's config path then runs it. These commands are
// example services, not a Forge CLI.
func Main(extra ...forge.Module) {
	root := flag.String("config", "configs", "configuration directory")
	checkConfig := flag.Bool("check-config", false, "validate configuration and print module status as JSON")
	var keys []string
	flag.Func("config-key", "print the winning source of a configuration key (repeatable)", func(key string) error {
		key = strings.TrimSpace(key)
		if key == "" {
			return fmt.Errorf("config key must not be empty")
		}
		keys = append(keys, key)
		return nil
	})
	flag.Parse()
	if err := run(context.Background(), options(*root, extra), *checkConfig || len(keys) > 0, keys); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, opts []forge.Option, checkConfig bool, keys []string) error {
	if checkConfig {
		report, err := forge.Preflight(ctx, keys, opts...)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	app, err := forge.NewContext(ctx, opts...)
	if err != nil {
		return err
	}
	return app.RunContext(ctx)
}
