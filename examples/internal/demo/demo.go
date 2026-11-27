// Package demo provides small shared example application entrypoints.
package demo

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/RongStudy/forgeGo/forge"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
)

// New assembles the selected example profile with only the supplied adapters.
func New(root string, extra []forge.Module, opts ...forge.Option) (*forge.App, error) {
	modules := []forge.Module{logmodule.New()}
	modules = append(modules, extra...)
	base := []forge.Option{forge.WithConfigDir(root), forge.WithModules(modules...)}
	return forge.New(append(base, opts...)...)
}

// Main parses the business app's config path then runs it. These commands are
// example services, not a Forge CLI.
func Main(extra ...forge.Module) {
	root := flag.String("config", "configs", "configuration directory")
	flag.Parse()
	a, err := New(*root, extra)
	if err == nil {
		err = a.RunContext(context.Background())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
