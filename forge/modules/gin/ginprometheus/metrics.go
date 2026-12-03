// Package ginprometheus instruments Gin requests with a private Prometheus registry.
package ginprometheus

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics holds the HTTP collectors for one application.
type Metrics struct {
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	inflight prometheus.Gauge
	handler  http.Handler
}

// New creates an isolated registry and registers its HTTP collectors.
func New() *Metrics {
	labels := []string{"method", "route", "status"}
	m := &Metrics{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "forge_http_requests_total",
			Help: "Number of completed HTTP requests.",
		}, labels),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "forge_http_request_duration_seconds",
			Help: "Duration of completed HTTP requests in seconds.",
		}, labels),
		inflight: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "forge_http_inflight_requests",
			Help: "Number of HTTP requests currently being handled.",
		}),
	}
	registry := prometheus.NewRegistry()
	// These fixed, distinct descriptors are the first registrations in this registry.
	registry.MustRegister(m.requests, m.duration, m.inflight)
	m.handler = promhttp.HandlerFor(registry, promhttp.HandlerOpts{})
	return m
}

// Handler serves the metrics for this instance.
func (m *Metrics) Handler() http.Handler { return m.handler }

// Middleware records completed requests and tracks requests in flight. A
// nonempty scrapePath excludes routes with that template from all three metrics.
// Install it before recovery middleware so recovered panics use the final status.
func (m *Metrics) Middleware(scrapePath string) gin.HandlerFunc {
	return func(c *gin.Context) {
		route := c.FullPath()
		if scrapePath != "" && route == scrapePath {
			c.Next()
			return
		}
		if route == "" {
			route = "(unmatched)"
		}
		m.inflight.Inc()
		defer m.inflight.Dec()
		start := time.Now()
		c.Next()
		elapsed := time.Since(start).Seconds()
		method := methodLabel(c.Request.Method)
		status := strconv.Itoa(c.Writer.Status())
		m.requests.WithLabelValues(method, route, status).Inc()
		m.duration.WithLabelValues(method, route, status).Observe(elapsed)
	}
}

func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodConnect, http.MethodOptions, http.MethodTrace:
		return method
	default:
		return "OTHER"
	}
}
