// Package gintest runs a Forge Gin application in process for HTTP tests.
package gintest

import (
	"context"
	"net/http"
	"testing"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/forge/modules/gin"
	"github.com/RongStudy/forgeGo/toolkit/config"
)

// Start starts an App with its regular modules, Gin middleware and routes. It
// returns an http.Handler for httptest requests and shuts down with t.Cleanup.
// Defaults use the test environment and an empty temporary config directory. Pass App options to
// register extra modules or read fixtures. Start constructs its own Gin module.
func Start(t testing.TB, routes gin.Routes, opts ...forge.Option) http.Handler {
	t.Helper()
	return StartWithOptions(t, []gin.Option{gin.WithRoutes(routes)}, opts...)
}

// StartWithOptions is Start with explicit Gin options for route setup,
// middleware and dependencies.
func StartWithOptions(t testing.TB, ginOpts []gin.Option, opts ...forge.Option) http.Handler {
	t.Helper()
	serverOptions := append(append([]gin.Option(nil), ginOpts...), gin.WithoutListener())
	appOptions := []forge.Option{forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Test), forge.WithModules(gin.New(serverOptions...))}
	app, err := forge.NewContext(t.Context(), append(appOptions, opts...)...)
	if err != nil {
		t.Fatalf("configure Forge test app: %v", err)
	}
	t.Cleanup(func() {
		if err := app.Shutdown(context.Background()); err != nil {
			t.Errorf("shut down Forge test app: %v", err)
		}
	})
	if err := app.Start(t.Context()); err != nil {
		t.Fatalf("start Forge test app: %v", err)
	}
	engine, err := gin.Get(app)
	if err != nil {
		t.Fatalf("get Forge test handler: %v", err)
	}
	return engine.Handler()
}
