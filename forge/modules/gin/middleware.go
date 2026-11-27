package gin

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/toolkit/logcontext"
	native "github.com/gin-gonic/gin"
)

// DefaultMiddleware returns request ID, access logging, recovery and CORS.
// To adjust order or disable parts, pass a factory to WithMiddleware.
func DefaultMiddleware(a *forge.App, c Config) []native.HandlerFunc {
	chain := []native.HandlerFunc{RequestID(c), AccessLog(a), Recovery(a)}
	if len(c.CORS.Origins) > 0 {
		chain = append(chain, CORS(c.CORS))
	}
	return chain
}

// RequestID accepts a bounded safe ID only from an explicitly trusted peer,
// otherwise generates a random identifier and publishes it in the response.
func RequestID(cfg Config) native.HandlerFunc {
	var proxies []netip.Prefix
	for _, v := range cfg.TrustedProxies {
		if p, e := prefix(v); e == nil {
			proxies = append(proxies, p)
		}
	}
	return func(c *native.Context) {
		var id string
		if cfg.TrustRequestID {
			host, _, _ := net.SplitHostPort(c.Request.RemoteAddr)
			a, e := netip.ParseAddr(host)
			if e == nil {
				for _, p := range proxies {
					if p.Contains(a) || p.Contains(a.Unmap()) {
						candidate := c.GetHeader("X-Request-ID")
						if len(candidate) > 0 && len(candidate) <= 64 && headerToken(candidate) {
							id = candidate
						}
						break
					}
				}
			}
		}
		if id == "" {
			var buf [16]byte
			if _, err := rand.Read(buf[:]); err != nil {
				c.AbortWithStatus(http.StatusServiceUnavailable)
				return
			}
			id = hex.EncodeToString(buf[:])
		}
		c.Header("X-Request-ID", id)
		previous := logcontext.From(c.Request.Context())
		previous.Request = id
		c.Request = c.Request.WithContext(logcontext.WithIDs(c.Request.Context(), previous))
		c.Next()
	}
}

// AccessLog records route templates, never raw URL, query, body or headers.
func AccessLog(a *forge.App) native.HandlerFunc {
	return func(c *native.Context) {
		start := time.Now()
		c.Next()
		path := c.FullPath()
		if path == "" {
			path = "(unmatched)"
		}
		a.Log(c.Request.Context(), slog.LevelInfo, "HTTP request", slog.String("method", c.Request.Method), slog.String("path", path), slog.Int("status", c.Writer.Status()), slog.Duration("latency", time.Since(start)), slog.String("client_ip", c.ClientIP()))
	}
}

// Recovery logs a stack (not panic values or request dumps) and sends a generic 500.
// http.ErrAbortHandler is net/http's deliberate "abort this response" signal
// (also raised for client disconnects by reverse proxies). Re-panic the exact sentinel so
// the server aborts the connection quietly instead of logging an ERROR.
func Recovery(a *forge.App) native.HandlerFunc {
	return func(c *native.Context) {
		defer func() {
			if r := recover(); r != nil {
				if err, ok := r.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(http.ErrAbortHandler)
				}
				a.Log(c.Request.Context(), slog.LevelError, "HTTP handler panic", slog.String("stack", string(debug.Stack())))
				c.AbortWithStatus(http.StatusInternalServerError)
			}
		}()
		c.Next()
	}
}

// CORS sets response headers only for allowed origins and validates preflights.
func CORS(cfg CORSConfig) native.HandlerFunc {
	origins := append([]string(nil), cfg.Origins...)
	methods := append([]string(nil), cfg.Methods...)
	headers := append([]string(nil), cfg.Headers...)
	if len(methods) == 0 {
		methods = []string{"GET", "HEAD", "POST", "OPTIONS"}
	}
	return func(c *native.Context) {
		// The response differs by Origin even when this request has none, so a
		// shared cache must not serve a non-CORS response to a CORS request.
		c.Writer.Header().Add("Vary", "Origin")
		origin := c.GetHeader("Origin")
		if origin == "" {
			c.Next()
			return
		}
		allowed := slices.Contains(origins, origin)
		wild := !cfg.Credentials && slices.Contains(origins, "*")
		method := c.GetHeader("Access-Control-Request-Method")
		preflight := c.Request.Method == http.MethodOptions && method != ""
		if !allowed && !wild {
			if preflight {
				c.AbortWithStatus(http.StatusForbidden)
			} else {
				c.Next()
			}
			return
		}
		if preflight {
			c.Writer.Header().Add("Vary", "Access-Control-Request-Method")
			c.Writer.Header().Add("Vary", "Access-Control-Request-Headers")
			if !slices.Contains(methods, method) {
				c.AbortWithStatus(http.StatusForbidden)
				return
			}
			if requested := c.GetHeader("Access-Control-Request-Headers"); requested != "" {
				for _, h := range strings.Split(requested, ",") {
					if !slices.ContainsFunc(headers, func(allowed string) bool { return strings.EqualFold(allowed, strings.TrimSpace(h)) }) {
						c.AbortWithStatus(http.StatusForbidden)
						return
					}
				}
			}
		}
		if wild {
			origin = "*"
		}
		c.Header("Access-Control-Allow-Origin", origin)
		if cfg.Credentials {
			c.Header("Access-Control-Allow-Credentials", "true")
		}
		if preflight {
			c.Header("Access-Control-Allow-Methods", strings.Join(methods, ", "))
			if len(headers) > 0 {
				c.Header("Access-Control-Allow-Headers", strings.Join(headers, ", "))
			}
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
