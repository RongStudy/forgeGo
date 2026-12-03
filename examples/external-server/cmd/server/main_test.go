package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/RongStudy/forgeGo/forge"
	ginmodule "github.com/RongStudy/forgeGo/forge/modules/gin"
	"github.com/RongStudy/forgeGo/toolkit/config"
	"github.com/gin-gonic/gin"
)

type testService struct {
	start func(context.Context) error
	stop  func(context.Context) error
}

func (testService) Name() string                           { return "test_service" }
func (testService) DependsOn() []string                    { return nil }
func (testService) Init(context.Context, *forge.App) error { return nil }
func (m testService) Start(ctx context.Context) error      { return m.start(ctx) }
func (m testService) Stop(ctx context.Context) error       { return m.stop(ctx) }

type notifyingTestService struct {
	testService
	started func(context.Context)
}

func (notifyingTestService) Name() string        { return "notifying_service" }
func (notifyingTestService) DependsOn() []string { return []string{"test_service"} }
func (m notifyingTestService) Started(ctx context.Context) {
	m.started(ctx)
}

func newTestApp(t *testing.T, modules ...forge.Module) *forge.App {
	t.Helper()
	app, err := forge.New(forge.WithConfigDir(t.TempDir()), forge.WithEnvironment(config.Test), forge.WithModules(modules...))
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for the server")
		var zero T
		return zero
	}
}

func TestServeCancelsStartupAndRollsBack(t *testing.T) {
	stop, cancel := context.WithCancel(t.Context())
	defer cancel()
	started, rolledBack, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	app := newTestApp(t, testService{
		start: func(ctx context.Context) error {
			close(started)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
				return errors.New("test cleanup released the startup")
			}
		},
		stop: func(ctx context.Context) error {
			close(rolledBack)
			return ctx.Err()
		},
	})
	listener := listenLocal(t)
	result := make(chan error, 1)
	go func() { result <- serve(stop, app, listener, func() {}) }()
	receive(t, started)
	cancel()
	if err := receive(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("startup returned %v, want context.Canceled", err)
	}
	receive(t, rolledBack)
	if app.State() != forge.StateFailed {
		t.Fatalf("App state after rollback = %s", app.State())
	}
	if conn, err := listener.Accept(); !errors.Is(err, net.ErrClosed) {
		if conn != nil {
			_ = conn.Close()
		}
		t.Fatalf("startup did not close the listener: %v", err)
	}
}

func TestServeStopsAppWhenCanceledDuringStartupNotification(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure error
	}{
		{name: "cancellation only"},
		{name: "critical service failure", failure: errors.New("critical service failure during startup notification")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testStartupNotificationCancellation(t, tc.failure)
		})
	}
}

func testStartupNotificationCancellation(t *testing.T, failure error) {
	t.Helper()
	stop, cancel := context.WithCancel(t.Context())
	defer cancel()
	startup := make(chan context.Context, 1)
	released := make(chan struct{})
	release := sync.OnceFunc(func() { close(released) })
	defer release()

	stopped := make(chan string, 2)
	stopErr := errors.New("test module stop error")
	stopModule := func(name string, result error) func(context.Context) error {
		return func(ctx context.Context) error {
			if err := ctx.Err(); err != nil {
				t.Errorf("%s received a canceled Stop context: %v", name, err)
			}
			if _, ok := ctx.Deadline(); !ok {
				t.Errorf("%s received a Stop context without a deadline", name)
			}
			stopped <- name
			return result
		}
	}
	start := func(context.Context) error { return nil }
	app := newTestApp(t, testService{start: start, stop: stopModule("test_service", nil)}, notifyingTestService{
		testService: testService{start: start, stop: stopModule("notifying_service", stopErr)},
		started: func(ctx context.Context) {
			startup <- ctx
			<-released
		},
	})
	listener := listenLocal(t)
	result := make(chan error, 1)
	go func() { result <- serve(stop, app, listener, func() {}) }()

	// Started runs after all modules have started but before App.Start returns.
	lifetime := receive(t, startup)
	if state := app.State(); state != forge.StateRunning {
		t.Fatalf("App state during startup notification = %s, want running", state)
	}
	if failure != nil {
		app.Fail("test_service", failure)
	}
	cancel()
	receive(t, lifetime.Done())
	release()

	err := receive(t, result)
	if state := app.State(); state != forge.StateStopped {
		t.Fatalf("App state after serve returned = %s, want stopped (serve error: %v)", state, err)
	}
	if !errors.Is(err, context.Canceled) || !errors.Is(err, stopErr) {
		t.Fatalf("serve returned %v, want both cancellation and the module stop error", err)
	}
	if failure != nil && !errors.Is(err, failure) {
		t.Fatalf("serve returned %v, want the reported critical failure %v in the error chain", err, failure)
	}
	for _, want := range []string{"notifying_service", "test_service"} {
		if got := receive(t, stopped); got != want {
			t.Fatalf("stopped module %s, want %s", got, want)
		}
	}
}

func TestServeWaitsForAppShutdownBudget(t *testing.T) {
	listener := listenLocal(t)
	configDir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		stop, cancel := context.WithCancel(t.Context())
		defer cancel()
		startup := make(chan context.Context)
		release := make(chan struct{})
		stopErr := errors.New("slow module stop error")
		module := testService{
			start: func(context.Context) error { return nil },
			stop: func(ctx context.Context) error {
				select {
				case <-time.After(20 * time.Second):
					return stopErr
				case <-ctx.Done():
					return ctx.Err()
				}
			},
		}
		notifier := notifyingTestService{
			testService: testService{start: module.start, stop: func(context.Context) error { return nil }},
			started:     func(ctx context.Context) { startup <- ctx; <-release },
		}
		app, err := forge.New(forge.WithConfigDir(configDir), forge.WithEnvironment(config.Test),
			forge.WithModules(module, notifier), forge.WithOverrides(map[string]any{"app": map[string]any{"shutdown_timeout": "30s"}}))
		if err != nil {
			t.Fatal(err)
		}
		result := make(chan error, 1)
		go func() { result <- serve(stop, app, listener, func() {}) }()
		lifetime := <-startup
		cancel()
		<-lifetime.Done()
		close(release)

		if err := <-result; !errors.Is(err, context.Canceled) || !errors.Is(err, stopErr) || errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("serve returned %v, want cancellation and the slow module's stop error", err)
		}
		if state := app.State(); state != forge.StateStopped {
			t.Errorf("App state after serve returned = %s, want stopped", state)
		}
		// Let the cleanup goroutine finish even if serve returned too early.
		<-app.Done()
	})
}

func TestServeDrainsBeforeStoppingApp(t *testing.T) {
	for _, failDuringDrain := range []bool{false, true} {
		name := "signal"
		if failDuringDrain {
			name = "service failure during drain"
		}
		t.Run(name, func(t *testing.T) {
			stop, cancel := context.WithCancel(t.Context())
			defer cancel()
			upgrades, closeUpgrades := context.WithCancel(t.Context())
			defer closeUpgrades()
			started := make(chan context.Context, 1)
			requestStarted, requestFinished, released := make(chan struct{}), make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(released) })
			defer release()
			stoppingErr := errors.New("stopped before the handler finished")
			app := newTestApp(t, testService{
				start: func(ctx context.Context) error { started <- ctx; return nil },
				stop: func(context.Context) error {
					select {
					case <-requestFinished:
						return nil
					default:
						return stoppingErr
					}
				},
			}, ginmodule.New(ginmodule.WithoutListener(), ginmodule.WithRoutes(func(_ *forge.App, router *gin.Engine) error {
				router.GET("/", func(c *gin.Context) {
					close(requestStarted)
					defer close(requestFinished)
					<-released
					c.Status(http.StatusNoContent)
				})
				router.GET("/upgrade", func(c *gin.Context) { serveUpgrade(upgrades, c) })
				return nil
			})))
			listener := listenLocal(t)
			result := make(chan error, 1)
			go func() { result <- serve(stop, app, listener, closeUpgrades) }()
			appContext := receive(t, started)
			conn, err := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(t.Context(), "tcp", listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := fmt.Fprintf(conn, "GET /upgrade HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: forge-demo\r\n\r\n", listener.Addr()); err != nil {
				t.Fatal(err)
			}
			upgraded := bufio.NewReader(conn)
			response, err := http.ReadResponse(upgraded, &http.Request{Method: http.MethodGet})
			if err != nil {
				t.Fatal(err)
			}
			if err := response.Body.Close(); err != nil || response.StatusCode != http.StatusSwitchingProtocols {
				t.Fatalf("upgrade response = %s, close error = %v", response.Status, err)
			}
			client := &http.Client{Timeout: 4 * time.Second}
			requestResult := make(chan error, 1)
			go func() {
				res, err := client.Get("http://" + listener.Addr().String())
				if err == nil {
					err = res.Body.Close()
					if res.StatusCode != http.StatusNoContent {
						err = errors.Join(err, errors.New(res.Status))
					}
				}
				requestResult <- err
			}()
			receive(t, requestStarted)
			cancel()
			receive(t, upgrades.Done())
			if _, err := upgraded.ReadByte(); !errors.Is(err, io.EOF) {
				t.Fatalf("upgrade stream returned %v, want EOF during drain", err)
			}
			if err := appContext.Err(); err != nil || app.State() != forge.StateRunning {
				t.Fatalf("drain canceled the running App: %v, state = %s", err, app.State())
			}
			var want error
			if failDuringDrain {
				want = errors.New("service failed while the HTTP handler was draining")
				app.Fail("test_service", want)
			}
			release()
			if err := receive(t, requestResult); err != nil {
				t.Fatal(err)
			}
			if err := receive(t, result); !errors.Is(err, want) || errors.Is(err, stoppingErr) {
				t.Fatalf("serve returned %v, want %v", err, want)
			}
			if app.State() != forge.StateStopped || appContext.Err() == nil {
				t.Fatalf("App did not stop after the drain: %s", app.State())
			}
		})
	}
}

func TestDrainHTTPReportsHandlersStillRunningAfterClose(t *testing.T) {
	var requests sync.WaitGroup
	started, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		defer requests.Done()
		close(started)
		<-r.Context().Done()
		close(canceled)
		<-release
	}))
	defer server.Close()
	defer close(release)
	client := &http.Client{Timeout: 4 * time.Second}
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		res, err := client.Get(server.URL)
		if err == nil {
			_, _ = io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()
		}
	}()
	receive(t, started)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	drained, err := drainHTTP(ctx, server.Config, &requests, 0)
	if drained || !errors.Is(err, context.Canceled) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("drain returned (%v, %v) while the handler was still running", drained, err)
	}
	receive(t, canceled)
	receive(t, clientDone)
}
