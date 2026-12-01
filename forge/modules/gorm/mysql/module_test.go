package mysql_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/RongStudy/forgeGo/forge"
	gormmodule "github.com/RongStudy/forgeGo/forge/modules/gorm"
	"github.com/RongStudy/forgeGo/forge/modules/gorm/mysql"
	"github.com/RongStudy/forgeGo/toolkit/config"
	"gorm.io/gorm"
)

func newApp(t *testing.T, database map[string]any) (*forge.App, error) {
	t.Helper()
	return forge.New(forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Test), forge.WithModules(mysql.New()),
		forge.WithOverrides(map[string]any{"database": database}))
}

func TestMySQLConfigValidation(t *testing.T) {
	for name, dsn := range map[string]string{"missing": "", "invalid": "secret-malformed-dsn"} {
		t.Run(name, func(t *testing.T) {
			_, err := newApp(t, map[string]any{"enabled": true, "dsn": dsn})
			var detail *config.Error
			if !errors.As(err, &detail) || detail.Path != "database.dsn" || strings.Contains(err.Error(), "secret") {
				t.Fatalf("want a safe configuration error, got %v", err)
			}
		})
	}
	if _, err := newApp(t, map[string]any{"driver": "mysql"}); !errors.Is(err, config.ErrUnknownField) {
		t.Fatalf("legacy driver field should not silently select a driver: %v", err)
	}
	if _, err := newApp(t, map[string]any{"enabled": false, "dsn": "secret-malformed-dsn"}); err != nil {
		t.Fatal("disabled database validated MySQL DSN", err)
	}
}

func TestNamedMySQLConfigValidation(t *testing.T) {
	t.Setenv("FORGE_DATABASE_REPORTS_DSN", "secret-malformed-dsn")
	_, err := forge.Preflight(t.Context(), nil, forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Test),
		forge.WithModules(mysql.NewNamed("reports")), forge.WithOverrides(map[string]any{
			"database_reports": map[string]any{"enabled": true},
		}))
	var detail *config.Error
	if !errors.As(err, &detail) || detail.Path != "database_reports.dsn" || strings.Contains(err.Error(), "secret") {
		t.Fatalf("want a safe named configuration error, got %v", err)
	}
}

func TestMySQLIntegration(t *testing.T) {
	dsn := os.Getenv("FORGE_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set FORGE_TEST_MYSQL_DSN to run real MySQL integration")
	}
	a, err := newApp(t, map[string]any{"enabled": true, "dsn": dsn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	ctx := t.Context()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if !a.Readiness(ctx).Ready {
		t.Fatal("MySQL readiness failed")
	}
	db, err := gormmodule.Get(a)
	if err != nil || db.Dialector.Name() != "mysql" {
		t.Fatal("expected MySQL GORM handle", err)
	}
	var one int
	if e := db.WithContext(ctx).Raw("SELECT 1").Scan(&one).Error; e != nil || one != 1 {
		t.Fatal("native query failed")
	}
	if e := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return tx.Exec("SELECT 1").Error }); e != nil {
		t.Fatal("native transaction failed")
	}
	pool, err := gormmodule.SQLDB(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if pool.PingContext(ctx) == nil {
		t.Fatal("shutdown did not close MySQL pool")
	}
}
