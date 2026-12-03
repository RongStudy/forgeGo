package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RongStudy/forgeGo/forge"
	httpmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	"github.com/RongStudy/forgeGo/toolkit/config"
	"github.com/RongStudy/forgeGo/toolkit/logger"
	"github.com/gin-gonic/gin"
)

func TestServiceInfoRoute(t *testing.T) {
	var logs bytes.Buffer
	opts := appOptions("../../configs", false, []logger.Option{logger.WithOutput(&logs, nil)}, httpmodule.WithoutListener())
	handler := startTestApp(t, append(opts, forge.WithOverrides(map[string]any{
		"app":    map[string]any{"name": "example-test"},
		"logger": map[string]any{"min_level": "debug", "format": "json", "output": "stdout"},
	})))

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	if response.Code != http.StatusOK || response.Body.String() != `{"service":"example-test"}` {
		t.Fatalf("unexpected service response: %d %s", response.Code, response.Body.String())
	}
	requestID := response.Header().Get("X-Request-ID")
	for _, line := range strings.Split(logs.String(), "\n") {
		if requestID != "" && strings.Contains(line, `"message":"render service metadata"`) &&
			strings.Contains(line, `"request_id":"`+requestID+`"`) {
			return
		}
	}
	t.Fatalf("missing controller log for request %q: %s", requestID, logs.String())
}

func startTestApp(t *testing.T, opts []forge.Option) http.Handler {
	t.Helper()
	app, err := forge.NewContext(t.Context(), append(opts, forge.WithEnvironment(config.Test))...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Shutdown(context.Background()); err != nil {
			t.Errorf("shut down test app: %v", err)
		}
	})
	if err := app.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	handler, err := httpmodule.HTTPHandler(app)
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func TestPrometheus(t *testing.T) {
	request := func(handler http.Handler, method, path string, want int) string {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), method, path, nil))
		if response.Code != want {
			t.Fatalf("%s %s: got status %d, want %d", method, path, response.Code, want)
		}
		return response.Body.String()
	}
	disabled := startTestApp(t, appOptions("../../configs", false, nil, httpmodule.WithoutListener()))
	request(disabled, http.MethodGet, "/metrics", http.StatusNotFound)

	routes := httpmodule.WithRoutes(func(_ *forge.App, router *gin.Engine) error {
		router.GET("/items/:id", func(c *gin.Context) {
			metrics := httptest.NewRecorder()
			router.ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			if !strings.Contains(metrics.Body.String(), "\nforge_http_inflight_requests 1\n") {
				t.Errorf("in-flight request not reflected in scrape:\n%s", metrics.Body.String())
			}
			c.Status(http.StatusNoContent)
		})
		router.GET("/panic", func(*gin.Context) { panic("test recovery") })
		return nil
	})
	handler := startTestApp(t, appOptions("../../configs", true, nil, httpmodule.WithoutListener(), routes))
	request(handler, http.MethodGet, "/items/123?filter=example", http.StatusNoContent)
	request(handler, http.MethodGet, "/items/456", http.StatusNoContent)
	request(handler, "CUSTOM", "/unknown-123", http.StatusNotFound)
	request(handler, http.MethodGet, "/panic", http.StatusInternalServerError)
	body := request(handler, http.MethodGet, "/metrics", http.StatusOK)
	for _, sample := range []string{
		`forge_http_requests_total{method="GET",route="/items/:id",status="204"} 2`,
		`forge_http_request_duration_seconds_count{method="GET",route="/items/:id",status="204"} 2`,
		`forge_http_requests_total{method="OTHER",route="(unmatched)",status="404"} 1`,
		`forge_http_requests_total{method="GET",route="/panic",status="500"} 1`,
		`forge_http_inflight_requests 0`,
	} {
		if !strings.Contains(body, "\n"+sample+"\n") {
			t.Errorf("metrics missing sample %q:\n%s", sample, body)
		}
	}
	if strings.Contains(body, `route="/metrics"`) || strings.Contains(body, "/items/123") || strings.Contains(body, "unknown-123") {
		t.Errorf("metrics contain scrape traffic or raw paths:\n%s", body)
	}
	other := startTestApp(t, appOptions("../../configs", true, nil, httpmodule.WithoutListener()))
	if body := request(other, http.MethodGet, "/metrics", http.StatusOK); strings.Contains(body, "forge_http_requests_total") {
		t.Errorf("second App shares request counts:\n%s", body)
	}
}
