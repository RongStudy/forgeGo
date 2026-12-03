package main

import (
	"github.com/RongStudy/forgeGo/forge"
	httpmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	"github.com/RongStudy/forgeGo/forge/modules/gin/ginprometheus"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
	"github.com/RongStudy/forgeGo/toolkit/logger"
	"github.com/gin-gonic/gin"
)

// appOptions creates fresh modules for each startup, preflight, or test run.
func appOptions(root string, enablePrometheus bool, logOptions []logger.Option, httpOptions ...httpmodule.Option) []forge.Option {
	serverOptions := []httpmodule.Option{httpmodule.WithRoutes(registerRoutes)}
	if enablePrometheus {
		const scrapePath = "/metrics"
		metrics := ginprometheus.New()
		serverOptions = append(serverOptions,
			httpmodule.WithMiddleware(func(app *forge.App, cfg httpmodule.Config) []gin.HandlerFunc {
				return append([]gin.HandlerFunc{metrics.Middleware(scrapePath)}, httpmodule.DefaultMiddleware(app, cfg)...)
			}),
			httpmodule.WithRoutes(func(_ *forge.App, router *gin.Engine) error {
				router.GET(scrapePath, gin.WrapH(metrics.Handler()))
				return nil
			}),
		)
	}
	return []forge.Option{
		forge.WithConfigDir(root),
		forge.WithModules(logmodule.New(logOptions...), httpmodule.New(append(serverOptions, httpOptions...)...)),
	}
}
