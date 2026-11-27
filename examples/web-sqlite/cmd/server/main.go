package main

import (
	"context"
	"database/sql"

	"github.com/RongStudy/forgeGo/examples/internal/demo"
	"github.com/RongStudy/forgeGo/examples/internal/web"
	gormmodule "github.com/RongStudy/forgeGo/forge/modules/gorm"
	"github.com/RongStudy/forgeGo/toolkit/database"
	"github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed" // SQLite engine embedded in the example
	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"
)

func sqliteModule() *gormmodule.Module {
	return gormmodule.New(
		func(_ context.Context, cfg database.Config) (*sql.DB, error) { return driver.Open(cfg.DSN) },
		func(_ context.Context, pool *sql.DB) gorm.Dialector { return gormlite.OpenDB(pool) },
	)
}

func main() { demo.Main(web.Module(), sqliteModule()) }
