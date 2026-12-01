package main

import (
	"github.com/RongStudy/forgeGo/forge"
	ginmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	"github.com/gin-gonic/gin"
)

func registerDatabaseRoutes(app *forge.App, router *gin.Engine, controller databaseController) {
	api := router.Group("/api/v1")
	api.GET("/database/totals", ginmodule.Handler(app, controller.totals))
}
