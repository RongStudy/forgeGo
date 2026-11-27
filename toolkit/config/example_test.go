package config_test

import (
	"context"
	"fmt"

	"github.com/RongStudy/forgeGo/toolkit/config"
)

func ExampleLoader_Load() {
	type App struct {
		Name string `toml:"name"`
	}
	type Logger struct {
		MinLevel string `toml:"min_level"`
	}
	loader, err := config.NewLoader(map[string]any{
		"app": App{}, "logger": Logger{},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := loader.Load(context.Background(), config.LoadOptions{
		BaseDir: "testdata/configs", Environment: config.Production,
		Defaults: map[string]any{"logger": map[string]any{"min_level": "warn"}},
		Env:      []config.EnvBinding{{Name: "FORGE_EXAMPLE_LOG_LEVEL", Key: "logger.min_level"}},
		Overrides: map[string]any{
			"logger": map[string]any{"min_level": "error"},
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	var app App
	if err := snapshot.Decode("app", &app); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(app.Name, snapshot.Environment(), snapshot.Version())
	fmt.Println(snapshot)
	// Output:
	// config-example production 1
	// {"app":{"name":"config-example"},"logger":{"min_level":"error"}}
}
