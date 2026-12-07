package gin_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	httpmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
	"github.com/RongStudy/forgeGo/toolkit/config"
	"github.com/RongStudy/forgeGo/toolkit/logger"
	native "github.com/gin-gonic/gin"
)

func newApp(t *testing.T, m *httpmodule.Module, logger *slog.Logger, settings map[string]any, modules ...forge.Module) *forge.App {
	t.Helper()
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if settings == nil {
		settings = map[string]any{}
	}
	if _, ok := settings["addr"]; !ok {
		settings["addr"] = "127.0.0.1:0"
	}
	a, e := forge.New(forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Test), forge.WithFallbackLogger(logger), forge.WithModules(append([]forge.Module{m}, modules...)...), forge.WithOverrides(map[string]any{"server": settings}))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	return a
}
func request(t *testing.T, method, url string, headers map[string]string) (int, http.Header, string) {
	t.Helper()
	req, e := http.NewRequest(method, url, nil)
	if e != nil {
		t.Fatal(e)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: 3 * time.Second}
	res, e := client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer checkClose(t, res.Body)
	b, e := io.ReadAll(res.Body)
	if e != nil {
		t.Fatal(e)
	}
	return res.StatusCode, res.Header, string(b)
}

type syncedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}
func (b *syncedBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }

func checkClose(t *testing.T, resource io.Closer) {
	t.Helper()
	if err := resource.Close(); err != nil {
		t.Errorf("close test resource: %v", err)
	}
}

func TestHTTPHealthRecoveryAndSafeAccessLog(t *testing.T) {
	var logs syncedBuffer
	m := httpmodule.New(httpmodule.WithRoutes(func(_ *forge.App, e *native.Engine) error {
		e.GET("/read/:value", func(c *native.Context) { c.String(http.StatusOK, c.ClientIP()) })
		e.GET("/panic", func(*native.Context) { panic("hidden-panic") })
		return nil
	}))
	a := newApp(t, m, slog.New(slog.NewJSONHandler(&logs, nil)), nil)
	if e := a.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	root := "http://" + m.Address()
	for _, path := range []string{"/health/live", "/health/ready"} {
		if status, _, body := request(t, "GET", root+path, nil); status != 200 || !strings.Contains(body, "true") {
			t.Fatal(status, body)
		}
	}
	status, headers, body := request(t, "GET", root+"/read/hidden-path?secret=hidden-query", map[string]string{"X-Forwarded-For": "203.0.113.9", "X-Request-ID": "untrusted-id", "Authorization": "hidden-header", "Cookie": "hidden-cookie"})
	if status != 200 || body != "127.0.0.1" || headers.Get("X-Request-ID") == "untrusted-id" || len(headers.Get("X-Request-ID")) != 32 {
		t.Fatal(status, headers, body)
	}
	status, _, body = request(t, "GET", root+"/panic", nil)
	if status != 500 || strings.Contains(body, "hidden") {
		t.Fatal(status, body)
	}
	if e := a.Shutdown(context.Background()); e != nil {
		t.Fatal(e)
	}
	text := logs.String()
	if strings.Contains(text, "hidden-") || !strings.Contains(text, "/read/:value") || !strings.Contains(text, "HTTP handler panic") || !strings.Contains(text, "request_id") {
		t.Fatal(text)
	}
}

// http.ErrAbortHandler is a deliberate abort, not an application failure: the
// connection is dropped and no ERROR "HTTP handler panic" entry is produced.
func TestRecoveryLeavesAbortHandlerToServer(t *testing.T) {
	var logs syncedBuffer
	m := httpmodule.New(httpmodule.WithRoutes(func(_ *forge.App, e *native.Engine) error {
		e.GET("/abort", func(*native.Context) { panic(http.ErrAbortHandler) })
		e.GET("/panic", func(*native.Context) { panic("hidden-panic") })
		return nil
	}))
	a := newApp(t, m, slog.New(slog.NewJSONHandler(&logs, nil)), nil)
	if e := a.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	client := &http.Client{Timeout: 3 * time.Second}
	if res, e := client.Get("http://" + m.Address() + "/abort"); e == nil {
		_ = res.Body.Close()
		t.Fatalf("aborted response completed with status %d", res.StatusCode)
	}
	if strings.Contains(logs.String(), "HTTP handler panic") {
		t.Fatal("deliberate abort was logged as a panic")
	}
	if status, _, _ := request(t, "GET", "http://"+m.Address()+"/panic", nil); status != 500 {
		t.Fatalf("ordinary panic status %d", status)
	}
	if !strings.Contains(logs.String(), "HTTP handler panic") {
		t.Fatal("ordinary panic must still be logged")
	}
}

func TestWrappedAbortHandlerDoesNotReachNativeErrorLog(t *testing.T) {
	a := newApp(t, httpmodule.New(), nil, nil)
	engine := native.New()
	engine.Use(httpmodule.Recovery(a))
	engine.GET("/abort", func(*native.Context) {
		panic(fmt.Errorf("test detail: %w", http.ErrAbortHandler))
	})
	var nativeLogs syncedBuffer
	s := httptest.NewUnstartedServer(engine)
	s.Config.ErrorLog = log.New(&nativeLogs, "", 0)
	s.Start()
	defer s.Close()
	res, err := s.Client().Get(s.URL + "/abort")
	if err == nil {
		_ = res.Body.Close()
		t.Fatal("aborted response completed")
	}
	s.Close()
	if text := nativeLogs.String(); text != "" {
		t.Fatalf("native HTTP error log recorded a deliberate abort: %s", text)
	}
}

func TestTrustedProxyIDAndCORS(t *testing.T) {
	m := httpmodule.New()
	settings := map[string]any{"trusted_proxies": []string{"127.0.0.0/8"}, "trust_request_id": true, "cors": map[string]any{"origins": []string{"https://example.test"}, "methods": []string{"GET"}, "headers": []string{"X-Custom"}, "credentials": true}}
	a := newApp(t, m, nil, settings)
	if e := a.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	root := "http://" + m.Address()
	status, headers, _ := request(t, "OPTIONS", root+"/health/live", map[string]string{"Origin": "https://example.test", "Access-Control-Request-Method": "GET", "Access-Control-Request-Headers": "x-custom", "X-Request-ID": "from-proxy"})
	if status != 204 || headers.Get("Access-Control-Allow-Origin") != "https://example.test" || headers.Get("Access-Control-Allow-Credentials") != "true" || headers.Get("X-Request-ID") != "from-proxy" {
		t.Fatal(status, headers)
	}
	status, headers, _ = request(t, "OPTIONS", root+"/health/live", map[string]string{"Origin": "https://other.test", "Access-Control-Request-Method": "GET"})
	if status != 403 || headers.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal(status, headers)
	}
	status, _, _ = request(t, "OPTIONS", root+"/health/live", map[string]string{"Origin": "https://example.test", "Access-Control-Request-Method": "DELETE"})
	if status != 403 {
		t.Fatal(status)
	}
}

// Responses vary by Origin even for requests without one; otherwise a shared
// cache can hand a non-CORS response to a later cross-origin request.
func TestCORSVaryOriginPresentWithoutOriginHeader(t *testing.T) {
	m := httpmodule.New()
	a := newApp(t, m, nil, map[string]any{"cors": map[string]any{"origins": []string{"https://example.test"}}})
	if e := a.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	root := "http://" + m.Address()
	for name, h := range map[string]map[string]string{"no origin": nil, "denied origin": {"Origin": "https://other.test"}, "allowed origin": {"Origin": "https://example.test"}} {
		_, headers, _ := request(t, http.MethodGet, root+"/health/live", h)
		if !slices.Contains(headers.Values("Vary"), "Origin") {
			t.Fatalf("%s: Vary=%v", name, headers.Values("Vary"))
		}
		if n := len(headers.Values("Vary")); n != 1 {
			t.Fatalf("%s: duplicate Vary values %v", name, headers.Values("Vary"))
		}
	}
}

func TestCriticalFailureMakesHTTPUnreadyBeforeShutdown(t *testing.T) {
	m := httpmodule.New()
	a := newApp(t, m, nil, nil)
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	root := "http://" + m.Address()
	if status, _, _ := request(t, http.MethodGet, root+"/health/ready", nil); status != http.StatusOK {
		t.Fatal(status)
	}
	// A critical worker need not have a separate HealthModule probe.
	failure := errors.New("private worker failure")
	a.Fail("worker", failure)
	if err := a.Wait(t.Context()); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if status, _, body := request(t, http.MethodGet, root+"/health/ready", nil); status != http.StatusServiceUnavailable || strings.Contains(body, failure.Error()) {
		t.Fatal(status, body)
	}
	if status, _, _ := request(t, http.MethodGet, root+"/health/live", nil); status != http.StatusOK {
		t.Fatal("readiness changed liveness", status)
	}
}

func TestGracefulDrainAndShutdownHook(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(map[bool]string{false: "graceful", true: "deadline"}[force], func(t *testing.T) {
			started, release, hook := make(chan struct{}), make(chan struct{}), make(chan struct{})
			upgraded := make(chan net.Conn, 1)
			m := httpmodule.New(httpmodule.WithRoutes(func(_ *forge.App, e *native.Engine) error {
				e.GET("/upgrade", func(c *native.Context) {
					conn, rw, err := c.Writer.Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					upgraded <- conn
					if _, err := rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: test-protocol\r\n\r\n"); err != nil {
						t.Error(err)
					}
					if err := rw.Flush(); err != nil {
						t.Error(err)
					}
				})
				e.GET("/drain", func(c *native.Context) {
					close(started)
					select {
					case <-release:
						c.String(200, "complete")
					case <-c.Request.Context().Done():
					}
				})
				return nil
			}), httpmodule.WithShutdownHook(func(ctx context.Context) error {
				defer close(hook)
				if err := ctx.Err(); err != nil {
					t.Error("shutdown hook received an expired context", err)
					return err
				}
				select {
				case conn := <-upgraded:
					return conn.Close()
				case <-ctx.Done():
					return ctx.Err()
				}
			}))
			settings := map[string]any{}
			if force {
				settings["shutdown_timeout"] = "150ms"
			}
			a := newApp(t, m, nil, settings)
			if e := a.Start(context.Background()); e != nil {
				t.Fatal(e)
			}
			client := &http.Client{Timeout: 3 * time.Second}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+m.Address()+"/upgrade", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "test-protocol")
			upgrade, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer checkClose(t, upgrade.Body)
			if upgrade.StatusCode != http.StatusSwitchingProtocols {
				t.Fatal(upgrade.Status)
			}
			clientResult := make(chan error, 1)
			go func() {
				client := &http.Client{Timeout: 3 * time.Second}
				res, e := client.Get("http://" + m.Address() + "/drain")
				if e == nil {
					defer checkClose(t, res.Body)
					b, r := io.ReadAll(res.Body)
					if r != nil {
						e = r
					} else if string(b) != "complete" {
						e = errors.New("unexpected body")
					}
				}
				clientResult <- e
			}()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("handler not started")
			}
			stopped := make(chan error, 1)
			go func() { stopped <- a.Shutdown(context.Background()) }()
			if !force {
				select {
				case e := <-stopped:
					t.Fatalf("shutdown returned before drain: %v", e)
				case <-time.After(25 * time.Millisecond):
				}
				close(release)
			}
			select {
			case e := <-stopped:
				if force && !errors.Is(e, context.DeadlineExceeded) || !force && e != nil {
					t.Fatal(e)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("serve goroutine did not shut down")
			}
			select {
			case <-hook:
			default:
				t.Fatal("missing shutdown hook")
			}
			if e := <-clientResult; !force && e != nil {
				t.Fatal(e)
			}
			if _, err := upgrade.Body.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
				t.Fatal("upgraded connection did not close", err)
			}
		})
	}
}

type drainDependency struct{ stopped chan struct{} }

func (*drainDependency) Name() string                { return "drain_dependency" }
func (*drainDependency) DependsOn() []string         { return nil }
func (*drainDependency) Start(context.Context) error { return nil }
func (d *drainDependency) Init(_ context.Context, a *forge.App) error {
	return a.Provide(d.Name(), d)
}
func (d *drainDependency) Stop(context.Context) error {
	close(d.stopped)
	return nil
}

func TestManagedServerWaitsForHandlersAfterForcedClose(t *testing.T) {
	dependency := &drainDependency{stopped: make(chan struct{})}
	started, canceled, release, cleaned := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	finishRequest := sync.OnceFunc(func() { close(release) })
	m := httpmodule.New(httpmodule.WithDependencies(dependency.Name()), httpmodule.WithRoutes(func(_ *forge.App, e *native.Engine) error {
		e.GET("/drain", func(c *native.Context) {
			defer close(cleaned)
			close(started)
			<-c.Request.Context().Done()
			close(canceled)
			<-release
			select {
			case <-dependency.stopped:
				t.Error("dependency stopped during handler cleanup")
			default:
			}
		})
		return nil
	}))
	a := newApp(t, m, nil, map[string]any{"shutdown_timeout": "20ms"}, dependency)
	defer finishRequest()
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+m.Address()+"/drain", nil)
	if err != nil {
		t.Fatal(err)
	}
	requestDone := make(chan error, 1)
	go func() {
		res, err := http.DefaultClient.Do(req)
		if res != nil {
			_ = res.Body.Close()
		}
		requestDone <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("request did not reach handler", ctx.Err())
	}
	stopped := make(chan error, 1)
	go func() { stopped <- a.Shutdown(ctx) }()
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("forced close did not cancel the request", ctx.Err())
	}
	if err := <-requestDone; err == nil {
		t.Fatal("client request survived forced close")
	}
	select {
	case <-dependency.stopped:
		t.Fatal("dependency stopped before handler cleanup finished")
	case <-time.After(50 * time.Millisecond):
		// Give shutdown a chance to reach and block at the handler join.
	}
	finishRequest()
	if err := <-stopped; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown did not preserve the HTTP timeout: %v", err)
	}
	select {
	case <-cleaned:
	default:
		t.Fatal("handler still running after shutdown")
	}
	select {
	case <-dependency.stopped:
	default:
		t.Fatal("dependency was not stopped")
	}
}

func TestExternalServerDrainsBeforeAppShutdown(t *testing.T) {
	dependency := &drainDependency{stopped: make(chan struct{})}
	started, release, externalShutdown := make(chan struct{}), make(chan struct{}), make(chan struct{})
	moduleHook := make(chan struct{})
	m := httpmodule.New(httpmodule.WithoutListener(), httpmodule.WithDependencies(dependency.Name()),
		httpmodule.WithShutdownHook(func(context.Context) error {
			close(moduleHook)
			return nil
		}), httpmodule.WithRoutes(func(app *forge.App, e *native.Engine) error {
			e.GET("/drain", func(c *native.Context) {
				close(started)
				<-release
				d, err := forge.Get[*drainDependency](app, dependency.Name())
				if err != nil {
					c.Status(http.StatusServiceUnavailable)
					return
				}
				select {
				case <-d.stopped:
					c.Status(http.StatusServiceUnavailable)
				default:
					c.String(http.StatusOK, "drained with dependency")
				}
			})
			return nil
		}))
	a := newApp(t, m, nil, nil, dependency)
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	handler, err := httpmodule.HTTPHandler(a)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(handler)
	defer s.Close()
	finishRequest := sync.OnceFunc(func() { close(release) })
	defer finishRequest()
	s.Config.RegisterOnShutdown(func() { close(externalShutdown) })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+"/drain", nil)
	if err != nil {
		t.Fatal(err)
	}
	response := make(chan error, 1)
	go func() {
		res, err := s.Client().Do(req)
		if err == nil {
			body, readErr := io.ReadAll(res.Body)
			err = errors.Join(readErr, res.Body.Close())
			if err == nil && (res.StatusCode != http.StatusOK || string(body) != "drained with dependency") {
				err = fmt.Errorf("unexpected drain response: %d %q", res.StatusCode, body)
			}
		}
		response <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("request did not reach handler", ctx.Err())
	}
	serverStopped := make(chan error, 1)
	go func() { serverStopped <- s.Config.Shutdown(ctx) }()
	select {
	case <-externalShutdown:
	case <-ctx.Done():
		t.Fatal("external shutdown did not begin", ctx.Err())
	}
	select {
	case err := <-serverStopped:
		t.Fatalf("external shutdown returned during an active request: %v", err)
	default:
	}
	finishRequest()
	if err := <-response; err != nil {
		t.Fatal(err)
	}
	if err := <-serverStopped; err != nil {
		t.Fatal(err)
	}
	if err := a.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-dependency.stopped:
	default:
		t.Fatal("App did not stop the dependency")
	}
	select {
	case <-moduleHook:
		t.Fatal("module hook ran with an external listener")
	default:
	}
}

func TestTrailingSlashUsesStandardRequestHandling(t *testing.T) {
	var logs syncedBuffer
	m := httpmodule.New()
	a := newApp(t, m, slog.New(slog.NewJSONHandler(&logs, nil)), nil)
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	e, err := httpmodule.Get(a)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health/live/", nil))
	if w.Code != http.StatusNotFound || w.Header().Get("Location") != "" || w.Header().Get("X-Request-ID") == "" || !strings.Contains(logs.String(), "(unmatched)") {
		t.Fatal(w.Code, w.Header(), logs.String())
	}
}

func TestBindFailureAndDuplicateRoutes(t *testing.T) {
	occupied, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer checkClose(t, occupied)
	m := httpmodule.New()
	a := newApp(t, m, nil, map[string]any{"addr": occupied.Addr().String()})
	if e := a.Start(context.Background()); e == nil || a.State() != forge.StateFailed {
		t.Fatal(e, a.State())
	}
	m = httpmodule.New(httpmodule.WithRoutes(func(_ *forge.App, e *native.Engine) error {
		e.GET("/health/live", func(*native.Context) {})
		return nil
	}))
	a = newApp(t, m, nil, nil)
	if e := a.Start(context.Background()); e == nil || a.State() != forge.StateFailed {
		t.Fatal(e)
	}
}

func TestAppContextBindingPreservesGinHandlerLimit(t *testing.T) {
	for _, withoutListener := range []bool{false, true} {
		t.Run(fmt.Sprintf("without_listener=%t", withoutListener), func(t *testing.T) {
			opts := []httpmodule.Option{httpmodule.WithRoutes(func(app *forge.App, router *native.Engine) error {
				// Default middleware occupies three of Gin's 62 handler slots.
				handlers := make([]native.HandlerFunc, 59)
				for i := range handlers[:58] {
					handlers[i] = func(*native.Context) {}
				}
				handlers[58] = func(c *native.Context) {
					if forge.FromContext(c.Request.Context()).App() != app {
						t.Error("missing App binding in native handler")
					}
					c.Status(http.StatusNoContent)
				}
				router.GET("/max-handlers", handlers...)
				return nil
			})}
			if withoutListener {
				opts = append(opts, httpmodule.WithoutListener())
			}
			server := httpmodule.New(opts...)
			app := newApp(t, server, nil, nil)
			if err := app.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			if withoutListener {
				handler, err := httpmodule.HTTPHandler(app)
				if err != nil {
					t.Fatal(err)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/max-handlers", nil))
				if w.Code != http.StatusNoContent {
					t.Fatalf("unexpected response %d", w.Code)
				}
				return
			}
			if status, _, _ := request(t, http.MethodGet, "http://"+server.Address()+"/max-handlers", nil); status != http.StatusNoContent {
				t.Fatalf("unexpected response %d", status)
			}
		})
	}
}

func TestPreflightAndStartupAgreeOnGinMode(t *testing.T) {
	mismatch := native.ReleaseMode
	if native.Mode() == mismatch {
		mismatch = native.TestMode
	}
	for _, mode := range []string{"", native.Mode(), mismatch} {
		t.Run(fmt.Sprintf("mode=%q", mode), func(t *testing.T) {
			var routeCalls int
			server := httpmodule.New(httpmodule.WithoutListener(), httpmodule.WithRoutes(func(*forge.App, *native.Engine) error {
				routeCalls++
				return nil
			}))
			opts := []forge.Option{
				forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Test), forge.WithModules(server),
				forge.WithOverrides(map[string]any{"server": map[string]any{"mode": mode}}),
			}
			_, checkErr := forge.Preflight(t.Context(), nil, opts...)
			if routeCalls != 0 {
				t.Fatal("Preflight registered routes")
			}
			app, err := forge.New(opts...)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = app.Shutdown(context.Background()) })
			startErr := app.Start(t.Context())
			if mode != mismatch {
				if checkErr != nil || startErr != nil || routeCalls != 1 {
					t.Fatalf("preflight=%v startup=%v route calls=%d", checkErr, startErr, routeCalls)
				}
				return
			}
			for _, got := range []error{checkErr, startErr} {
				detail, ok := errors.AsType[*config.Error](got)
				if !ok || detail.Path != "server.mode" || detail.Source != "overrides" || !errors.Is(got, config.ErrValidation) {
					t.Fatalf("expected server.mode validation error: %v", got)
				}
			}
			if routeCalls != 0 {
				t.Fatal("invalid mode reached route setup")
			}
		})
	}
}

func TestMiddlewareReplacementAndValidation(t *testing.T) {
	m := httpmodule.New(httpmodule.WithMiddleware(func(*forge.App, httpmodule.Config) []native.HandlerFunc {
		return []native.HandlerFunc{func(c *native.Context) { c.Header("X-Own", "yes"); c.Next() }}
	}))
	a := newApp(t, m, nil, nil)
	if e := a.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	e, err := httpmodule.Get(a)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest("GET", "/health/live", nil))
	if w.Header().Get("X-Own") != "yes" || w.Header().Get("X-Request-ID") != "" {
		t.Fatal(w.Header())
	}
	bad := httpmodule.DefaultConfig()
	bad.CORS = httpmodule.CORSConfig{Origins: []string{"*"}, Credentials: true}
	if e := bad.Validate(); e == nil {
		t.Fatal("insecure CORS accepted")
	}
	bad = httpmodule.DefaultConfig()
	bad.TrustRequestID = true
	if e := bad.Validate(); e == nil {
		t.Fatal("untrusted request IDs allowed")
	}
}

// blockingHandler blocks the "HTTP listener started" diagnostic until released.
type blockingHandler struct {
	message string
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (*blockingHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *blockingHandler) target() string {
	if h.message != "" {
		return h.message
	}
	return "HTTP listener started"
}
func (h *blockingHandler) block() {
	h.once.Do(func() { close(h.entered) })
	<-h.release
}
func (h *blockingHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message == h.target() {
		h.block()
	}
	return nil
}
func (h *blockingHandler) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(h.target())) {
		h.block()
	}
	return len(p), nil
}
func (h *blockingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *blockingHandler) WithGroup(string) slog.Handler      { return h }

func TestBlockedFallbackStartupLogDoesNotPreventShutdown(t *testing.T) {
	h := &blockingHandler{message: "using fallback logger", entered: make(chan struct{}), release: make(chan struct{})}
	m := httpmodule.New()
	a := newApp(t, m, slog.New(h), nil)
	var once sync.Once
	unblock := func() { once.Do(func() { close(h.release) }) }
	defer unblock()
	start := make(chan error, 1)
	go func() { start <- a.Start(context.Background()) }()
	select {
	case <-h.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("fallback diagnostic was never written")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := a.Shutdown(ctx); err != nil {
		t.Fatalf("fallback logger blocked Shutdown: %v", err)
	}
	assertStoppedListener(t, a, m)
	unblock()
	select {
	case err := <-start:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Start did not return after the fallback log was released")
	}
}

func TestRunContextStopsWhileStartupNotificationIsBlocked(t *testing.T) {
	for _, reason := range []string{"root cancellation", "critical module error"} {
		t.Run(reason, func(t *testing.T) {
			h := &blockingHandler{entered: make(chan struct{}), release: make(chan struct{})}
			m := httpmodule.New()
			a := newApp(t, m, nil, nil, logmodule.New(logger.WithOutput(h, nil)))
			var once sync.Once
			unblock := func() { once.Do(func() { close(h.release) }) }
			defer unblock()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			run := make(chan error, 1)
			go func() { run <- a.RunContext(ctx) }()
			select {
			case <-h.entered:
			case <-time.After(3 * time.Second):
				t.Fatal("startup notifier was never entered")
			}
			var want error
			if reason == "root cancellation" {
				cancel()
			} else {
				want = errors.New("critical fixture failure")
				a.Fail("fixture", want)
			}
			select {
			case <-a.Done():
			case <-time.After(time.Second):
				t.Fatal("RunContext did not clean up while its notifier was blocked")
			}
			assertStoppedListener(t, a, m)
			unblock()
			select {
			case err := <-run:
				if !errors.Is(err, want) {
					t.Fatalf("RunContext: %v, want %v", err, want)
				}
			case <-time.After(time.Second):
				t.Fatal("RunContext did not return after its notifier was released")
			}
		})
	}
}

func assertStoppedListener(t *testing.T, a *forge.App, m *httpmodule.Module) {
	t.Helper()
	if a.State() != forge.StateStopped {
		t.Fatalf("state = %s", a.State())
	}
	select {
	case <-a.Done():
	default:
		t.Fatal("Done is still open")
	}
	if conn, err := net.DialTimeout("tcp", m.Address(), 200*time.Millisecond); err == nil {
		_ = conn.Close()
		t.Fatal("listener still accepts connections")
	}
}

type failingStart struct{}

func (failingStart) Name() string                           { return "failing" }
func (failingStart) DependsOn() []string                    { return []string{"gin"} }
func (failingStart) Init(context.Context, *forge.App) error { return nil }
func (failingStart) Start(context.Context) error            { return errors.New("start failed") }
func (failingStart) Stop(context.Context) error             { return nil }

func TestBlockedStartupLogDoesNotPreventShutdown(t *testing.T) {
	h := &blockingHandler{entered: make(chan struct{}), release: make(chan struct{})}
	var unblock sync.Once
	release := func() { unblock.Do(func() { close(h.release) }) }
	t.Cleanup(release)
	m := httpmodule.New()
	a := newApp(t, m, slog.New(h), nil)
	startErr := make(chan error, 1)
	go func() { startErr <- a.Start(context.Background()) }()
	select {
	case <-h.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("startup diagnostic was never written")
	}
	addr := m.Address()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	began := time.Now()
	if err := a.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown with a blocked log sink: %v", err)
	}
	if d := time.Since(began); d > time.Second {
		t.Fatalf("Shutdown took %v", d)
	}
	select {
	case <-a.Done():
	default:
		t.Fatal("Done is still open")
	}
	if a.State() != forge.StateStopped {
		t.Fatalf("state = %v", a.State())
	}
	if c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatal("listener still accepts connections")
	}
	release()
	if err := <-startErr; err != nil {
		t.Fatalf("Start: %v", err)
	}
}

func TestBlockedStartupLogDoesNotDelayRollback(t *testing.T) {
	h := &blockingHandler{entered: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(func() { close(h.release) })
	m := httpmodule.New()
	a := newApp(t, m, slog.New(h), nil, failingStart{})
	errC := make(chan error, 1)
	go func() { errC <- a.Start(context.Background()) }()
	select {
	case err := <-errC:
		if err == nil || !strings.Contains(err.Error(), "start failed") {
			t.Fatalf("unexpected rollback error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("rollback waited for the blocked log sink")
	}
	select {
	case <-h.entered:
		t.Fatal("startup diagnostic was written on the rollback path")
	default:
	}
	if a.State() != forge.StateFailed {
		t.Fatalf("state = %v", a.State())
	}
	if c, err := net.DialTimeout("tcp", m.Address(), 200*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatal("listener survived rollback")
	}
}
