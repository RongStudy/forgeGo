package main

import (
	"net/http"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/gin-gonic/gin"
)

func serviceInfo(ctx forge.Context, c *gin.Context) {
	ctx.Debug("render service metadata")
	c.JSON(http.StatusOK, gin.H{"service": ctx.App().Settings().Name})
}
