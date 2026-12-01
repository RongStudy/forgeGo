package main

import (
	"context"
	"database/sql"

	"github.com/RongStudy/forgeGo/examples/internal/demo"
	"github.com/RongStudy/forgeGo/examples/internal/web"
	"github.com/RongStudy/forgeGo/forge"
	sqlmodule "github.com/RongStudy/forgeGo/forge/modules/database"
	ginmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	gormmodule "github.com/RongStudy/forgeGo/forge/modules/gorm"
	"github.com/RongStudy/forgeGo/toolkit/database"
	"github.com/gin-gonic/gin"
	"github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed" // SQLite engine embedded in the example
	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"
)

const reportsConnection = "reports"

func openSQLite(_ context.Context, cfg database.Config) (*sql.DB, error) {
	return driver.Open(cfg.DSN)
}

func sqliteDialect(_ context.Context, pool *sql.DB) gorm.Dialector {
	return gormlite.OpenDB(pool)
}

func sqliteModules(serverOptions ...ginmodule.Option) []forge.Module {
	primary := gormmodule.New(openSQLite, sqliteDialect)
	reports := sqlmodule.NewNamed(reportsConnection, openSQLite)
	routes := func(app *forge.App, router *gin.Engine) error {
		db, err := gormmodule.Get(app)
		if err != nil {
			return err
		}
		pool, err := sqlmodule.GetNamed(app, reportsConnection)
		if err != nil {
			return err
		}
		registerDatabaseRoutes(app, router, databaseController{primary: db, reports: pool})
		return nil
	}
	opts := []ginmodule.Option{ginmodule.WithDependencies(primary.Name(), reports.Name()), ginmodule.WithRoutes(routes)}
	return []forge.Module{primary, reports, web.Module(append(opts, serverOptions...)...)}
}

func main() { demo.Main(sqliteModules()...) }
