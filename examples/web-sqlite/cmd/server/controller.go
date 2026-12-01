package main

import (
	"database/sql"
	"net/http"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type databaseController struct {
	primary *gorm.DB
	reports *sql.DB
}

func (controller databaseController) totals(ctx forge.Context, c *gin.Context) {
	queryCtx, cancel := ctx.WithTimeout(time.Second)
	defer cancel()
	queryCtx.Trace("querying SQLite example pools")

	var primary, reports int
	if err := controller.primary.WithContext(queryCtx).Raw("SELECT 2").Scan(&primary).Error; err != nil {
		queryCtx.Error("primary query failed")
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "database unavailable"})
		return
	}
	if err := controller.reports.QueryRowContext(queryCtx, "SELECT 3").Scan(&reports); err != nil {
		queryCtx.Error("reports query failed")
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "database unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"primary": primary, "reports": reports, "total": primary + reports})
}
