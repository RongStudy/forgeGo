package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/RongStudy/forgeGo/examples/internal/demo"
	"github.com/RongStudy/forgeGo/examples/internal/web"
	"github.com/RongStudy/forgeGo/forge"
	sqlmodule "github.com/RongStudy/forgeGo/forge/modules/database"
	ginmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	gormmodule "github.com/RongStudy/forgeGo/forge/modules/gorm"
	"github.com/RongStudy/forgeGo/toolkit/config"
	"gorm.io/gorm"
)

func TestSQLiteExample(t *testing.T) {
	a, err := demo.New("../../configs", []forge.Module{sqliteModule(), web.Module()},
		forge.WithEnvironment(config.Test), forge.WithOverrides(map[string]any{
			"server":   map[string]any{"addr": "127.0.0.1:0"},
			"database": map[string]any{"dsn": ":memory:", "max_open_conns": 1},
		}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	ctx := t.Context()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	engine, err := ginmodule.Get(a)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	var health forge.Health
	if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil || w.Code != http.StatusOK || !health.Ready {
		t.Fatalf("unexpected readiness response: %d %s (%v)", w.Code, w.Body.String(), err)
	}
	found := false
	for _, c := range health.Components {
		found = found || c == (forge.Probe{Name: "database", Ready: true, Required: true})
	}
	if !found {
		t.Fatal("missing SQLite probe in HTTP response")
	}
	db, err := gormmodule.Get(a)
	if err != nil || db.Dialector.Name() != "sqlite" {
		t.Fatal("expected SQLite GORM handle", err)
	}
	pool, err := gormmodule.SQLDB(a)
	if err != nil || pool.Stats().MaxOpenConnections != 1 {
		t.Fatal("unexpected SQLite pool", err)
	}
	if native, err := db.DB(); err != nil || native != pool {
		t.Fatal("GORM is not using the App-owned pool", err)
	}
	if native, err := sqlmodule.Get(a); err != nil || native != pool {
		t.Fatal("SQL-only getter returned a different pool", err)
	}
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("CREATE TABLE example (value INTEGER NOT NULL)").Error; err != nil {
			return err
		}
		return tx.Exec("INSERT INTO example (value) VALUES (?)", 42).Error
	}); err != nil {
		t.Fatal(err)
	}
	var value int
	if err := pool.QueryRowContext(ctx, "SELECT value FROM example").Scan(&value); err != nil || value != 42 {
		t.Fatal("SQL did not observe the committed GORM transaction", err)
	}
	if err := a.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if pool.PingContext(ctx) == nil {
		t.Fatal("shutdown did not close SQLite")
	}
}
