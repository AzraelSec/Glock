package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"runtime"

	"github.com/AzraelSec/glock/internal/event"
	"github.com/AzraelSec/glock/internal/process"
	"github.com/AzraelSec/glock/internal/task"
)

// ErrStopUnconfirmed means shutdown could not confirm a component stopped.
var ErrStopUnconfirmed = errors.New("component termination not confirmed")

// maxConcurrentActions bounds how many component lifecycle operations
// (fork/exec or signal-and-wait) run simultaneously during workspace
// start/stop. Unbounded fan-out would fire a fork/exec and SIGINT storm
// from a single keypress on large workspaces.
var maxConcurrentActions = max(runtime.NumCPU(), 2)

func (o *Orchestrator) StartComponent(name string) error {
	starts, err := o.startSelection([]string{name}, requireNew, nil)
	if err != nil {
		return err
	}
	return starts.WaitStartup()
}

func (o *Orchestrator) launch(ctx context.Context, name string, checkDependencies func() error) (<-chan process.ProcessState, error) {
	if p, ok := o.procMgr.Get(name); ok {
		if p.State == process.Running {
			return nil, process.ErrAlreadyRunning
		}
		if p.State == process.Stopping {
			return nil, process.ErrStopping
		}
	}
	// A completed/crashed previous execution still needs its cleanup.
	if o.needsCleanup(name) {
		if err := o.stopComponent(name); err != nil {
			return nil, err
		}
	}
	cfg := o.cfg.Components[name]
	dir := cfg.ExecutionDir(o.cfg.Sources, o.rootDir)
	env := loadEnv(dir, cfg.EnvFilenames)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	o.lifecycleMu.Lock()
	o.cleanup[name] = cleanupState{env: env}
	o.lifecycleMu.Unlock()
	o.bus.Publish(event.Event{Name: event.ComponentStarting, Component: name})
	if cfg.On != nil {
		if err := o.startHooks(ctx, cfg.On, name, dir, env, func(key string) {
			o.lifecycleMu.Lock()
			state := o.cleanup[name]
			state.steps = append(state.steps, key)
			o.cleanup[name] = state
			o.lifecycleMu.Unlock()
		}); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := checkDependencies(); err != nil {
		return nil, err
	}
	return o.procMgr.StartTracked(process.StartRequest{Component: name, Command: cfg.Run, ExecDir: dir, Env: env})
}

func (o *Orchestrator) needsCleanup(name string) bool {
	o.lifecycleMu.Lock()
	defer o.lifecycleMu.Unlock()
	_, ok := o.cleanup[name]
	return ok
}

// StopComponent awaits cleanup even when the main process already exited.
func (o *Orchestrator) StopComponent(name string) error {
	return o.stopSelection([]string{name}, name)
}

func (o *Orchestrator) stopComponent(name string) error {
	err := o.cleanupComponent(name)
	o.lifecycleMu.Lock()
	if o.stopping && err != nil {
		o.cleanupErrors = append(o.cleanupErrors, err)
	}
	o.lifecycleMu.Unlock()
	return err
}

func (o *Orchestrator) cleanupComponent(name string) error {
	o.lifecycleMu.Lock()
	state, eligible := o.cleanup[name]
	o.lifecycleMu.Unlock()
	if !eligible {
		return fmt.Errorf("%w: %s", process.ErrNotRunning, name)
	}
	o.bus.Publish(event.Event{Name: event.ComponentStopping, Component: name})
	var errs []error
	if proc, ok := o.procMgr.Get(name); ok && proc.State == process.Running {
		if err := o.procMgr.Stop(name); err != nil && !errors.Is(err, process.ErrNotRunning) {
			return fmt.Errorf("%s: %w: %w", name, ErrStopUnconfirmed, err)
		}
	}
	cfg := o.cfg.Components[name]
	if cfg.On != nil {
		errs = append(errs, o.cleanupHooks(cfg.On, state.steps, name,
			cfg.ExecutionDir(o.cfg.Sources, o.rootDir), state.env))
	}
	o.lifecycleMu.Lock()
	delete(o.cleanup, name)
	o.lifecycleMu.Unlock()
	return errors.Join(errs...)
}

// Restart follows the same cleanup/setup paths and reloads dotenv values.
func (o *Orchestrator) RestartComponent(name string) error {
	starts, err := o.startSelection([]string{name}, replaceRunning, nil)
	if err != nil {
		return err
	}
	return starts.WaitStartup()
}

// RunTask admits an ordinary task owned by the application work context.
func (o *Orchestrator) RunTask(name string) error {
	done, err := o.begin()
	if err != nil {
		return err
	}
	defer done()
	t, ok := o.cfg.Tasks[name]
	if !ok {
		return fmt.Errorf("task %q not found", name)
	}
	_, err = o.taskMgr.RunContext(o.workCtx, &task.Task{
		Name: name, Description: t.Description, Command: t.Run, ExecDir: o.rootDir,
		State: task.Pending, Output: process.NewRingOutput(0),
	})
	return err
}

// StartWorkspace starts the workspace and its prerequisites.
func (o *Orchestrator) StartWorkspace(name string) error {
	names, ok := o.componentNamesForWorkspace(name)
	if !ok {
		return fmt.Errorf("workspace %q not found", name)
	}
	o.bus.Publish(event.Event{
		Name:    event.WorkspaceStarting,
		Payload: &event.WorkspacePayload{Workspace: name, Components: len(names)},
	})

	starts, err := o.startSelection(names, reuseRunning, nil)
	if err != nil {
		return err
	}
	if err := starts.WaitStartup(); err != nil {
		return err
	}

	o.bus.Publish(event.Event{
		Name:    event.WorkspaceStarted,
		Payload: &event.WorkspacePayload{Workspace: name, Components: len(names)},
	})
	return nil
}

// StopWorkspace stops workspace members in reverse dependency order.
func (o *Orchestrator) StopWorkspace(name string) error {
	names, ok := o.componentNamesForWorkspace(name)
	if !ok {
		return fmt.Errorf("workspace %q not found", name)
	}
	o.bus.Publish(event.Event{
		Name:    event.WorkspaceStopping,
		Payload: &event.WorkspacePayload{Workspace: name, Components: len(names)},
	})

	if err := o.stopSelection(names, ""); err != nil {
		return err
	}

	o.bus.Publish(event.Event{
		Name:    event.WorkspaceStopped,
		Payload: &event.WorkspacePayload{Workspace: name, Components: len(names)},
	})
	return nil
}
