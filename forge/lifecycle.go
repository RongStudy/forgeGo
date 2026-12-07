package forge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
)

// Start initializes and starts modules in dependency order. The supplied
// context governs startup and service lifetime. On failure, all attempted
// resources are stopped in reverse order using a fresh bounded context.
func (a *App) Start(ctx context.Context) error {
	if err := a.startLocked(ctx); err != nil {
		return err
	}
	a.notifyStarted()
	return nil
}

func (a *App) startLocked(ctx context.Context) error {
	if err := a.lock(ctx); err != nil {
		return err
	}
	defer a.unlock()
	return a.start(ctx)
}

// notifyStarted runs after the lifecycle lock is released, so a blocked
// diagnostic sink cannot prevent Shutdown from acquiring it. Notifications run
// on the caller's goroutine; no diagnostic worker is started.
func (a *App) notifyStarted() {
	a.mu.RLock()
	run, running := a.run, a.state == StateRunning && !a.shutdownRequested
	fallback := a.log == nil
	a.mu.RUnlock()
	if !running || run.Err() != nil {
		return
	}
	if fallback {
		a.Log(run, slog.LevelInfo, "using fallback logger", slog.String("service", a.settings.Name))
	}
	for _, e := range a.ordered {
		if run.Err() != nil {
			return
		}
		if n, ok := e.module.(StartedNotifier); ok {
			n.Started(run)
		}
	}
}

func (a *App) start(ctx context.Context) error {
	a.mu.Lock()
	if a.state != StateNew || a.shutdownRequested {
		a.mu.Unlock()
		return ErrAppAlreadyRunning
	}
	a.state = StateInitializing
	lifetime, cancel := context.WithCancel(ctx)
	run := a.Context(lifetime)
	a.run, a.cancel = run, cancel
	reload, cancelReload := context.WithCancel(run)
	a.reloadCtx, a.cancelReload = reload, cancelReload
	a.mu.Unlock()
	if a.settings.ConfigWatch && a.watchStart == nil {
		return a.rollback(ctx, fmt.Errorf("%w: app.config_watch requires explicit dev.Enable", ErrDevelopmentFeatureUnavailable))
	}
	for _, e := range a.ordered {
		if err := run.Err(); err != nil {
			return a.rollback(ctx, err)
		}
		a.owned = append(a.owned, e)
		if err := e.module.Init(run, a); err != nil {
			return a.rollback(ctx, fmt.Errorf("init %s: %w", e.name, err))
		}
	}
	a.mu.Lock()
	a.state = StateInitialized
	a.mu.Unlock()
	for _, e := range a.ordered {
		if err := run.Err(); err != nil {
			return a.rollback(ctx, err)
		}
		if err := e.module.Start(run); err != nil {
			return a.rollback(ctx, fmt.Errorf("start %s: %w", e.name, err))
		}
	}
	if err := run.Err(); err != nil {
		return a.rollback(ctx, err)
	}
	if a.watchStart != nil {
		watch, err := a.watchStart(reload)
		if !isNil(watch) {
			a.watch = watch
		}
		if err != nil {
			return a.rollback(ctx, fmt.Errorf("start config watcher: %w", err))
		}
		if a.watch == nil {
			return a.rollback(ctx, fmt.Errorf("%w: nil config watcher", ErrDevelopmentFeatureUnavailable))
		}
	}
	a.mu.Lock()
	if err := run.Err(); err != nil {
		a.mu.Unlock()
		return a.rollback(ctx, err)
	}
	a.state = StateRunning
	a.mu.Unlock()
	return nil
}

func (a *App) rollback(ctx context.Context, cause error) error {
	a.mu.Lock()
	if a.failErr != nil && !errors.Is(cause, a.failErr) {
		cause = errors.Join(a.failErr, cause)
	}
	a.startErr = cause
	a.state = StateStopping
	a.mu.Unlock()
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.shutdownTimeout)
	defer cancel()
	return errors.Join(cause, a.finish(stop, StateFailed))
}

// Fail reports an unexpected critical service error without waiting for cleanup.
// It interrupts startup; Wait returns the first reported error. Do not report
// ordinary shutdown errors through Fail.
func (a *App) Fail(module string, err error) {
	if err == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.failErr == nil && (a.state == StateInitializing || a.state == StateInitialized || a.state == StateRunning) {
		a.failErr = fmt.Errorf("service %s: %w", module, err)
		close(a.failure)
		if a.state != StateRunning {
			a.cancel()
		}
	}
}

func (a *App) waitResult() error {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.failErr != nil {
		return a.failErr
	}
	return a.startErr
}

// Wait blocks until caller/lifetime cancellation, a critical error, or Stop.
// After termination it still returns the first service error (if any), or the
// startup error if startup failed. It does not itself release resources.
func (a *App) Wait(ctx context.Context) error {
	a.mu.RLock()
	state, run := a.state, a.run
	a.mu.RUnlock()
	if run == nil {
		return ErrAppNotRunning
	}
	switch state {
	case StateStopped, StateFailed:
		return a.waitResult()
	case StateRunning, StateStopping:
	default:
		return ErrAppNotRunning
	}
	select {
	case <-a.done:
		return a.waitResult()
	case <-a.failure:
		return a.waitResult()
	case <-ctx.Done():
		if err := a.waitResult(); err != nil {
			return err
		}
		return ctx.Err()
	case <-run.Done():
		if err := a.waitResult(); err != nil {
			return err
		}
		if state := a.State(); state == StateStopping || state == StateStopped {
			return nil
		}
		return run.Err()
	}
}

// Shutdown requests reverse-order cleanup and waits for the aggregated result.
// The caller's context bounds its wait. An accepted shutdown continues under
// app.shutdown_timeout once it can acquire the lifecycle lock. Stop callbacks
// must honor that budget. Repeated calls wait for the same cleanup.
func (a *App) Shutdown(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.requestShutdown(ctx)
	select {
	case <-a.done:
		return a.stopErr
	case <-ctx.Done():
		select {
		case <-a.done:
			return a.stopErr
		default:
			return ctx.Err()
		}
	}
}

func (a *App) requestShutdown(ctx context.Context) {
	// A reload can hold op while waiting for cancellation. Signal it before
	// waiting for op, but leave a running HTTP server's request context alive.
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.shutdownRequested || a.state == StateStopping || a.state == StateStopped || a.state == StateFailed {
		return // Cleanup already has an owner (including startup rollback).
	}
	a.shutdownRequested = true
	if a.cancelReload != nil {
		a.cancelReload()
	}
	if a.state == StateInitializing || a.state == StateInitialized {
		a.cancel()
	}
	go a.completeShutdown(context.WithoutCancel(ctx))
}

func (a *App) completeShutdown(ctx context.Context) {
	a.op <- struct{}{}
	defer a.unlock()
	state := a.State()
	if state == StateStopped || state == StateFailed {
		return // Startup rollback finished while shutdown waited for the lock.
	}
	stop, cancel := context.WithTimeout(ctx, a.shutdownTimeout)
	defer cancel()
	_ = a.finish(stop, StateStopped) // finish publishes stopErr for every Shutdown waiter.
}

func (a *App) finish(ctx context.Context, terminal State) error {
	ctx = a.Context(ctx)
	a.mu.Lock()
	a.state = StateStopping
	if a.cancelReload != nil {
		a.cancelReload()
	}
	a.mu.Unlock()
	var errs []error
	if a.watch != nil {
		var err error
		if w, ok := a.watch.(interface{ CloseContext(context.Context) error }); ok {
			// A watcher may already be in a synchronous diagnostic write.
			// Bound the wait without spawning another cleanup goroutine.
			err = w.CloseContext(ctx)
		} else {
			err = a.watch.Close()
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("close config watcher: %w", err))
		}
		a.watch = nil
	}
	for i := len(a.owned) - 1; i >= 0; i-- {
		e := a.owned[i]
		if err := e.module.Stop(ctx); err != nil {
			errs = append(errs, fmt.Errorf("stop %s: %w", e.name, err))
		}
		a.mu.Lock()
		delete(a.resources, e.name)
		a.mu.Unlock()
	}
	if a.cancel != nil {
		a.cancel()
	}
	if err := ctx.Err(); err != nil {
		errs = append(errs, err)
	}
	a.mu.Lock()
	a.state = terminal
	a.log = nil
	a.owned = nil
	a.stopErr = errors.Join(errs...)
	close(a.done)
	a.mu.Unlock()
	return a.stopErr
}

// Run manages start, SIGINT/SIGTERM waiting and graceful shutdown.
func (a *App) Run() error { return a.RunContext(context.Background()) }

// RunContext is Run with an explicit root context. Normal cancellation or
// signals after startup are graceful; critical failures remain returned errors.
// A synchronous startup notifier can delay RunContext's return, but not the
// cancellation-driven cleanup of application resources or closure of Done.
func (a *App) RunContext(ctx context.Context) error {
	run, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run.Err(); err != nil {
		return err
	}
	// Keep the module lifetime uncancelled until reverse shutdown completes;
	// HTTP request draining must not inherit an already cancelled base context.
	start, cancelStartup := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelStartup()
	stopCancel := context.AfterFunc(run, cancelStartup)
	if err := a.startLocked(start); err != nil {
		stopCancel()
		return err
	}
	stopCancel()
	// Drive the lifecycle independently of notifications, while keeping external
	// sinks on the caller's goroutine. No worker can be stranded in notifier I/O.
	result := make(chan error, 1)
	go func() {
		err := a.waitAndShutdown(run)
		cancel() // Release the signal subscription even if notification is blocked.
		result <- err
	}()
	a.notifyStarted()
	return <-result
}

func (a *App) waitAndShutdown(run context.Context) error {
	err := a.Wait(run)
	stopErr := a.Shutdown(context.WithoutCancel(run))
	// A failure can arrive after Wait returns due to a signal but before
	// shutdown closes the failure-reporting window.
	if result := a.waitResult(); result != nil {
		err = result
	} else if run.Err() != nil && errors.Is(err, run.Err()) {
		err = nil
	}
	return errors.Join(err, stopErr)
}
