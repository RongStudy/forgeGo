package gintest_test

import (
	"bytes"
	"context"
	"encoding/json"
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

func TestNativeHandlerLogsFromRequestContext(t *testing.T) {
	var logs bytes.Buffer
	handler := gintest.StartWithOptions(t, []ginmodule.Option{
		ginmodule.WithMiddleware(func(app *forge.App, cfg ginmodule.Config) []gin.HandlerFunc {
			return []gin.HandlerFunc{
				ginmodule.RequestID(cfg),
				func(c *gin.Context) {
					if forge.FromContext(c.Request.Context()).App() != app {
						t.Error("missing App binding in custom middleware")
					}
				},
			}
		}),
		ginmodule.WithRoutes(func(_ *forge.App, engine *gin.Engine) error {
			engine.GET("/refund", func(c *gin.Context) {
				// A compensating operation can outlive request cancellation.
				parent, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), time.Second)
				defer cancel()
				ctx := forge.FromContext(parent)
				ctx.Info("refund completed")
				c.Status(http.StatusNoContent)
			})
			return nil
		}),
	}, forge.WithModules(logmodule.New(logger.WithOutput(&logs, nil))))
	parent := logcontext.WithIDs(t.Context(), logcontext.IDs{Trace: "trace-1"})
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequestWithContext(parent, http.MethodGet, "/refund", nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("unexpected response status %d", w.Code)
	}
	var event map[string]any
	if err := json.Unmarshal(logs.Bytes(), &event); err != nil {
		t.Fatal(err)
	}
	requestID := w.Header().Get("X-Request-ID")
	if requestID == "" || event["request_id"] != requestID || event["trace_id"] != "trace-1" || event["message"] != "refund completed" {
		t.Fatalf("unexpected event: %v", event)
	}
}

func TestStartServesRoutesWithoutBinding(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := occupied.Close(); err != nil {
			t.Error(err)
		}
	}()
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
