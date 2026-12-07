package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	ginmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	logmodule "github.com/RongStudy/forgeGo/forge/modules/logger"
	"github.com/gin-gonic/gin"
)

func main() {
	configDir := flag.String("config", "configs", "configuration root")
	addr := flag.String("addr", "127.0.0.1:8080", "external HTTP listen address")
	flag.Parse()
	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(stop, *configDir, *addr)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(stop context.Context, configDir, addr string) error {
	upgrades, closeUpgrades := context.WithCancel(context.WithoutCancel(stop))
	defer closeUpgrades()
	app, err := forge.NewContext(stop, forge.WithConfigDir(configDir), forge.WithModules(logmodule.New(), ginmodule.New(
		ginmodule.WithoutListener(), ginmodule.WithRoutes(func(_ *forge.App, router *gin.Engine) error {
			router.GET("/", func(c *gin.Context) { c.String(http.StatusOK, "external server") })
			router.GET("/upgrade", func(c *gin.Context) { serveUpgrade(upgrades, c) })
			return nil
		}),
	)))
	if err != nil {
		return err
	}
	listener, err := (&net.ListenConfig{}).Listen(stop, "tcp", addr)
	if err != nil {
		return err
	}
	return serve(stop, app, listener, closeUpgrades)
}

func serve(stop context.Context, app *forge.App, listener net.Listener, closeUpgrades func()) error {
	defer func() { _ = listener.Close() }()
	if err := stop.Err(); err != nil {
		return err
	}
	// Cancel the App context on a signal during startup. After a successful
	// startup, keep the same context live until all HTTP handlers finish.
	lifetime, cancelLifetime := context.WithCancel(context.WithoutCancel(stop))
	defer cancelLifetime()
	unlinkStartup := context.AfterFunc(stop, cancelLifetime)
	startErr := app.Start(lifetime)
	unlinkStartup()
	if startErr != nil {
		return startErr
	}
	// Wait for cleanup under Forge's configured app.shutdown_timeout, even if
	// the startup callback canceled the service lifetime.
	shutdownCtx := context.WithoutCancel(lifetime)
	if err := stop.Err(); err != nil {
		appErr := app.Shutdown(shutdownCtx)
		// Wait returns any recorded failure without blocking on the canceled stop context.
		serviceErr := app.Wait(stop)
		if serviceErr == err { //nolint:errorlint // Keep service failures that wrap the stop context error.
			serviceErr = nil
		}
		return errors.Join(err, serviceErr, appErr)
	}
	handler, err := ginmodule.HTTPHandler(app)
	if err != nil {
		return errors.Join(err, app.Shutdown(shutdownCtx))
	}

	var admission sync.Mutex
	var requests sync.WaitGroup
	draining := false
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			admission.Lock()
			if draining {
				admission.Unlock()
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			requests.Add(1)
			admission.Unlock()
			defer requests.Done()
			handler.ServeHTTP(w, r)
		}),
	}
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			app.Fail("external-http", err)
		}
	}()
	app.Info(lifetime, "external HTTP listener started", slog.String("addr", listener.Addr().String()))
	serveErr := app.Wait(stop)
	if serveErr == stop.Err() { //nolint:errorlint // Only ignore cancellation returned directly by Wait.
		serveErr = nil
	}

	// Close admission before Wait begins. This also covers a handler that
	// has accepted a request but has yet to upgrade the connection.
	admission.Lock()
	draining = true
	admission.Unlock()
	closeUpgrades()
	ctx, cancel := context.WithTimeout(lifetime, 10*time.Second)
	defer cancel()
	drained, drainErr := drainHTTP(ctx, server, &requests, 2*time.Second)
	if !drained {
		// main exits on this error with the App's dependencies still open.
		return errors.Join(serveErr, drainErr)
	}
	appErr := app.Shutdown(shutdownCtx)
	// An App service can report its first failure during the HTTP drain.
	select {
	case <-app.Done():
		if serveErr == nil {
			serveErr = app.Wait(lifetime)
		}
	default:
	}
	return errors.Join(serveErr, drainErr, appErr)
}

func drainHTTP(ctx context.Context, server *http.Server, requests *sync.WaitGroup, joinBudget time.Duration) (drained bool, err error) {
	gracefulErr := server.Shutdown(ctx)
	if gracefulErr != nil {
		gracefulErr = errors.Join(gracefulErr, server.Close())
	}
	// Shutdown and Close both return without waiting for hijacked connections.
	// Close also returns before canceled ordinary handlers necessarily finish.
	done := make(chan struct{})
	go func() {
		requests.Wait()
		close(done)
	}()
	join, cancelJoin := context.WithTimeout(context.WithoutCancel(ctx), joinBudget)
	defer cancelJoin()
	select {
	case <-done:
		return true, gracefulErr
	case <-join.Done():
		return false, errors.Join(gracefulErr, fmt.Errorf("wait for handlers: %w", join.Err()))
	}
}

func serveUpgrade(shutdown context.Context, c *gin.Context) {
	if c.GetHeader("Upgrade") != "forge-demo" {
		c.Status(http.StatusBadRequest)
		return
	}
	conn, rw, err := c.Writer.Hijack()
	if err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(shutdown, func() { _ = conn.Close() })
	defer stop()
	if _, err := rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: forge-demo\r\n\r\n"); err != nil {
		return
	}
	if err := rw.Flush(); err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, rw)
}
