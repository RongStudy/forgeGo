package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/forge/modules/gin/gintest"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
	"github.com/RongStudy/forgeGo/toolkit/logger"
)

func TestServiceInfoRoute(t *testing.T) {
	var logs bytes.Buffer
	handler := gintest.Start(t, registerRoutes,
		forge.WithModules(logmodule.New(logger.WithOutput(&logs, nil))),
		forge.WithOverrides(map[string]any{
			"app":    map[string]any{"name": "example-test"},
			"logger": map[string]any{"min_level": "debug", "format": "json", "output": "stdout"},
		}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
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
