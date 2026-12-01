package main

import (
	"github.com/RongStudy/forgeGo/forge"
	httpmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	"github.com/gin-gonic/gin"
)

func registerRoutes(app *forge.App, router *gin.Engine) error {
	router.GET("/", httpmodule.Handler(app, serviceInfo))
	return nil
}
