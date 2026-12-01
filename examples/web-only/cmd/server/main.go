package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/RongStudy/forgeGo/forge"
	httpmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
)

func main() {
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
	if err := run(context.Background(), *checkConfig || len(keys) > 0, keys); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, checkConfig bool, keys []string) error {
	root := os.Getenv("FORGE_CONFIG_DIR")
	if root == "" {
		root = "configs"
	}
	httpServer := httpmodule.New(httpmodule.WithRoutes(registerRoutes))
	opts := []forge.Option{forge.WithConfigDir(root), forge.WithModules(logmodule.New(), httpServer)}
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
	if err := configureWatch(app); err != nil {
		return err
	}
	return app.RunContext(ctx)
}
