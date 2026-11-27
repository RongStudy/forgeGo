package main

import (
	"context"
	"fmt"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"

	"github.com/RongStudy/forgeGo/forge"
	httpmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
)

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	root := os.Getenv("FORGE_CONFIG_DIR")
	if root == "" {
		root = "configs"
	}
	httpServer := httpmodule.New(httpmodule.WithRoutes(func(a *forge.App, e *gin.Engine) error {
		e.GET("/", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"service": a.Settings().Name}) })
		return nil
	}))
	app, err := forge.NewContext(ctx, forge.WithConfigDir(root), forge.WithModules(logmodule.New(), httpServer))
	if err != nil {
		return err
	}
	if err := configureWatch(app); err != nil {
		return err
	}
	return app.RunContext(ctx)
}
