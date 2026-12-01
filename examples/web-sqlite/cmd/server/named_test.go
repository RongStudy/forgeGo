package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/RongStudy/forgeGo/forge"
	sqlmodule "github.com/RongStudy/forgeGo/forge/modules/database"
	ginmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	"github.com/RongStudy/forgeGo/forge/modules/gin/gintest"
	gormmodule "github.com/RongStudy/forgeGo/forge/modules/gorm"
	"github.com/RongStudy/forgeGo/toolkit/database"
	"github.com/gin-gonic/gin"
)

func TestNamedSQLAndGORM(t *testing.T) {
	var mainPool, reportPool *sql.DB
	t.Run("HTTP route uses both pools", func(t *testing.T) {
		t.Setenv("FORGE_DATABASE_REPORTS_DSN", ":memory:")
		main := sqlmodule.NewNamed("main", openSQLite)
		reports := gormmodule.NewNamed("reports", openSQLite, sqliteDialect)
		disabled := sqlmodule.NewNamed("disabled", func(context.Context, database.Config) (*sql.DB, error) {
			return nil, errors.New("disabled pool must not be opened")
		})
		routes := ginmodule.WithRoutes(func(app *forge.App, engine *gin.Engine) error {
			var err error
			mainPool, err = sqlmodule.GetNamed(app, "main")
			if err != nil {
				return err
			}
			db, err := gormmodule.GetNamed(app, "reports")
			if err != nil {
				return err
			}
			reportPool, err = gormmodule.NamedSQLDB(app, "reports")
			if err != nil {
				return err
			}
			if alias, err := sqlmodule.GetNamed(app, "reports"); err != nil || alias != reportPool || mainPool == reportPool {
				return errors.New("named modules did not publish distinct SQL pools")
			}
			if _, err := sqlmodule.GetNamed(app, "disabled"); !errors.Is(err, forge.ErrModuleDisabled) {
				return errors.New("named module did not report disabled state")
			}
			if _, err := sqlmodule.Get(app); !errors.Is(err, forge.ErrModuleNotRegistered) {
				return errors.New("named modules should coexist without requiring a default pool")
			}
			registerDatabaseRoutes(app, engine, databaseController{primary: db, reports: mainPool})
			return nil
		})
		handler := gintest.StartWithOptions(t, []ginmodule.Option{ginmodule.WithDependencies(main.Name(), reports.Name()), routes},
			forge.WithModules(main, reports, disabled), forge.WithOverrides(map[string]any{
				"database_main":    map[string]any{"enabled": true, "dsn": ":memory:", "connect_timeout": "30s"},
				"database_reports": map[string]any{"enabled": true, "connect_timeout": "30s"},
			}))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/database/totals", nil))
		if w.Code != http.StatusOK || w.Body.String() != `{"primary":2,"reports":3,"total":5}` {
			t.Fatalf("unexpected response: %d %s", w.Code, w.Body.String())
		}
	})
	if mainPool == nil || reportPool == nil || mainPool.PingContext(t.Context()) == nil || reportPool.PingContext(t.Context()) == nil {
		t.Fatal("test App did not close its named pools")
	}
}
