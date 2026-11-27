package demo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RongStudy/forgeGo/examples/internal/web"
	"github.com/RongStudy/forgeGo/forge"
	httpmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	gormmodule "github.com/RongStudy/forgeGo/forge/modules/gorm"
	"github.com/RongStudy/forgeGo/forge/modules/gorm/mysql"
	redismodule "github.com/RongStudy/forgeGo/forge/modules/redis"
	"github.com/RongStudy/forgeGo/toolkit/config"
	mini "github.com/alicebob/miniredis/v2"
)

func TestExampleProfiles(t *testing.T) {
	for _, tc := range []struct {
		name              string
		web, mysql, redis bool
	}{{"minimal", false, false, false}, {"web-only", true, false, false}, {"web-mysql", true, true, false}, {"web-redis", true, false, true}, {"full", true, true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join("..", "..", tc.name, "configs")
			if tc.name == "minimal" {
				root = filepath.Join("..", "..", "configs")
			}
			overrides := map[string]any{"logger": map[string]any{"min_level": "error"}}
			var modules []forge.Module
			if tc.mysql {
				modules = append(modules, mysql.New())
				dsn := os.Getenv("FORGE_TEST_MYSQL_DSN")
				ping := dsn != ""
				if dsn == "" {
					dsn = "forge@tcp(127.0.0.1:3306)/forge"
				}
				overrides["database"] = map[string]any{"dsn": dsn, "ping_on_start": ping, "health_required": ping}
			}
			if tc.redis {
				modules = append(modules, redismodule.New())
				addr := os.Getenv("FORGE_TEST_REDIS_ADDR")
				if addr == "" {
					addr = mini.RunT(t).Addr()
				}
				overrides["redis"] = map[string]any{"addr": addr}
			}
			// The sample factory doesn't expose the listener; use native Engine for
			// the / route, and real HTTP lifecycle is tested in the Gin module.
			if tc.web {
				modules = append(modules, web.Module())
				overrides["server"] = map[string]any{"addr": "127.0.0.1:0"}
			}
			a, e := New(root, modules, forge.WithEnvironment(config.Test), forge.WithOverrides(overrides))
			if e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if e := a.Start(ctx); e != nil {
				t.Fatal(e)
			}
			defer func() {
				if e := a.Shutdown(context.Background()); e != nil {
					t.Error(e)
				}
			}()
			if tc.web {
				engine, e := httpmodule.Get(a)
				if e != nil {
					t.Fatal(e)
				}
				w := httptest.NewRecorder()
				engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
				if w.Code != http.StatusOK {
					t.Fatal("example did not install routes")
				}
			}
			if tc.mysql {
				db, e := gormmodule.Get(a)
				if e != nil || db == nil {
					t.Fatal(e)
				}
			}
			if tc.redis {
				r, e := redismodule.Get(a)
				if e != nil || r.Ping(ctx).Err() != nil {
					t.Fatal("native Redis Ping failed", e)
				}
			}
		})
	}
}
