package gintest_test

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	ginmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	"github.com/RongStudy/forgeGo/forge/modules/gin/gintest"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
	"github.com/RongStudy/forgeGo/toolkit/logcontext"
	"github.com/RongStudy/forgeGo/toolkit/logger"
	"github.com/gin-gonic/gin"
)

func TestStartServesRoutesWithoutBinding(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	var app *forge.App
	var logs bytes.Buffer
	t.Run("in process", func(t *testing.T) {
		handler := gintest.Start(t, func(a *forge.App, engine *gin.Engine) error {
			app = a
			engine.GET("/items/:id", ginmodule.Handler(a, func(ctx forge.Context, c *gin.Context) {
				child, cancel := ctx.WithTimeout(time.Second)
				defer cancel()
				if ctx.App() != a || child.App() != a || c.Request.Context() != ctx || logcontext.From(child).Request == "" {
					t.Error("request Context or correlation ID was lost")
				}
				child.Trace("loading item")
				c.String(http.StatusOK, "%s", c.Param("id"))
			}))
			return nil
		}, forge.WithModules(logmodule.New(logger.WithOutput(&logs, nil))), forge.WithOverrides(map[string]any{
			"server": map[string]any{"addr": occupied.Addr().String()},
			"logger": map[string]any{"min_level": "trace"},
		}))
		parent, cancel := context.WithCancel(t.Context())
		defer cancel()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequestWithContext(parent, http.MethodGet, "/items/42", nil))
		requestID := w.Header().Get("X-Request-ID")
		if w.Code != http.StatusOK || w.Body.String() != "42" || requestID == "" {
			t.Fatalf("unexpected response: %d %q", w.Code, w.Body.String())
		}
		if !strings.Contains(logs.String(), `"request_id":"`+requestID+`"`) || !strings.Contains(logs.String(), `"message":"loading item"`) {
			t.Fatalf("missing correlated trace: %s", logs.String())
		}
		ready := httptest.NewRecorder()
		handler.ServeHTTP(ready, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
		if ready.Code != http.StatusOK {
			t.Fatalf("in-process App not ready: %s", ready.Body.String())
		}
		child, cancelChild := app.Context(parent).WithTimeout(time.Minute)
		defer cancelChild()
		cancel()
		if !errors.Is(child.Err(), context.Canceled) {
			t.Fatal("child did not inherit parent cancellation")
		}
	})
	if app == nil || app.State() != forge.StateStopped {
		t.Fatal("test App did not shut down with its subtest")
	}
}
