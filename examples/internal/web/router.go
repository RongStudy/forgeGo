// Package web provides the common controller and routes for the examples.
package web

import (
	"github.com/RongStudy/forgeGo/forge"
	httpmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	"github.com/gin-gonic/gin"
)

// Module returns a fresh Gin adapter with the common example routes.
func Module(opts ...httpmodule.Option) *httpmodule.Module {
	return httpmodule.New(append([]httpmodule.Option{httpmodule.WithRoutes(RegisterRoutes)}, opts...)...)
}

// RegisterRoutes installs the common example endpoints.
func RegisterRoutes(app *forge.App, router *gin.Engine) error {
	router.GET("/", httpmodule.Handler(app, serviceInfo))
	return nil
}
