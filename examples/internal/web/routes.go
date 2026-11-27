// Package web provides a small example route module.
package web

import (
	"net/http"

	"github.com/RongStudy/forgeGo/forge"
	httpmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	native "github.com/gin-gonic/gin"
)

// Module returns a fresh Gin adapter with a sample route.
func Module() *httpmodule.Module {
	return httpmodule.New(httpmodule.WithRoutes(func(a *forge.App, e *native.Engine) error {
		e.GET("/", func(c *native.Context) { c.JSON(http.StatusOK, native.H{"service": a.Settings().Name}) })
		return nil
	}))
}
