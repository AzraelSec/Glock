package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/process"
	"github.com/AzraelSec/glock/internal/runtime"
)

// componentStart represents one launch. The channels broadcast milestones
// to every dependent. Only the launch worker consumes the process exit result.
type componentStart struct {
	name        string
	launched    chan struct{}
	settled     chan struct{} // gate outcome, published before rollback
	startupDone chan struct{} // startup and any immediate rollback completed
	done        chan struct{} // process exited and batch failure cleanup completed

	status     runtime.StartupSnapshot // protected by lifecycleMu
	gateErr    error                   // published by settled
	startupErr error                   // published by startupDone
	result     error                   // published by done
}

type ComponentStarts []*componentStart

type startMode uint8

const (
	reuseRunning startMode = iota
	requireNew
	replaceRunning
)

func (starts ComponentStarts) WaitStartup() error {
	var errs []error
	for _, start := range starts {
		<-start.startupDone
		errs = append(errs, start.startupErr)
	}
	return errors.Join(errs...)
}

func (starts ComponentStarts) WaitExit() error {
	err, _ := starts.WaitExitContext(context.Background())
	return err
}

// WaitExitContext waits for launch workers without transferring shutdown
// ownership to the caller. Canceling the context interrupts only this wait and returns completed=false.
func (starts ComponentStarts) WaitExitContext(ctx context.Context) (err error, completed bool) {
	var errs []error
	for i, start := range starts {
		select {
		case <-ctx.Done():
			// A live launch earlier in the list must not hide a failure
			// from a launch that already finished.
			for _, remaining := range starts[i:] {
				select {
				case <-remaining.done:
					errs = append(errs, remaining.result)
				default:
				}
			}
			return errors.Join(errs...), false
		case <-start.done:
			errs = append(errs, start.result)
		}
	}
	return errors.Join(errs...), true
}

// PlanComponents includes transitive prerequisites once, before their
// dependents. Component names and dependency lists are traversed consistently.
func (o *Orchestrator) PlanComponents(roots []string) ([]string, error) {
	var order []string
	visiting := make(map[string]bool)
	visited := make(map[string]bool)
	var visit func(string) error
	visit = func(name string) error {
		if visited[name] {
			return nil
		}
		if visiting[name] {
			return fmt.Errorf("component dependency cycle at %q", name)
		}
		cfg, ok := o.cfg.Components[name]
		if !ok {
			return fmt.Errorf("component %q not found", name)
		}
		visiting[name] = true
		for _, dep := range slices.Sorted(maps.Keys(cfg.DependsOn)) {
			if err := visit(dep); err != nil {
				return err
			}
		}
		delete(visiting, name)
		visited[name] = true
		order = append(order, name)
		return nil
	}
	for _, name := range roots {
		if err := visit(name); err != nil {
			return nil, err
		}
	}
	return order, nil
}

// StartComponents starts a batch and reports failures as they happen, before
// cleanup. Waiting for exit also returns failures and cleanup errors.
func (o *Orchestrator) StartComponents(roots []string, report func(error)) (ComponentStarts, error) {
	return o.startSelection(roots, reuseRunning, report)
}

func (o *Orchestrator) startSelection(roots []string, mode startMode, report func(error)) (ComponentStarts, error) {
	names, err := o.PlanComponents(roots)
	if err != nil {
		return nil, err
	}
	// Sample reusable launches before reserving any new ones. A completed
	// startup is reusable only while its process is still running.
	reusable := make(map[string]*componentStart, len(names))
	for {
		o.lifecycleMu.Lock()
		clear(reusable)
		var finishing <-chan struct{}
		for _, name := range names {
			current := o.starts[name]
			if current == nil || closed(current.done) {
				continue
			}
			if !closed(current.startupDone) || o.procMgr.IsRunning(name) {
				reusable[name] = current
				continue
			}
			if !o.busy[name] {
				finishing = current.done
				break
			}
		}
		if finishing == nil || o.stopping {
			break
		}
		o.lifecycleMu.Unlock()
		select {
		case <-finishing:
		case <-o.workCtx.Done():
			return nil, ErrShuttingDown
		}
	}
	defer o.lifecycleMu.Unlock()
	if o.stopping {
		return nil, ErrShuttingDown
	}
	for _, name := range names {
		if o.busy[name] {
			return nil, fmt.Errorf("component %q lifecycle action already in flight", name)
		}
		current := o.starts[name]
		if mode == reuseRunning || name != roots[0] || current == nil || closed(current.done) {
			continue
		}
		if mode == requireNew && o.procMgr.IsRunning(name) {
			return nil, fmt.Errorf("component %q: %w", name, process.ErrAlreadyRunning)
		}
		if mode == requireNew || !closed(current.startupDone) {
			return nil, fmt.Errorf("component %q: %w", name, process.ErrStarting)
		}
	}
	var starts ComponentStarts
	for _, name := range names {
		current := reusable[name]
		restart := mode == replaceRunning && name == roots[0]
		if current != nil && !restart {
			starts = append(starts, current)
			continue
		}
		start := &componentStart{
			name: name, launched: make(chan struct{}), settled: make(chan struct{}),
			startupDone: make(chan struct{}), done: make(chan struct{}),
			status: runtime.StartupSnapshot{State: runtime.StartupWaiting},
		}
		dependencies := make(map[string]*componentStart)
		for dep := range o.cfg.Components[name].DependsOn {
			dependencies[dep] = o.starts[dep]
		}
		start.status.Detail = strings.Join(slices.Sorted(maps.Keys(dependencies)), ", ")
		o.starts[name] = start
		starts = append(starts, start)
		o.actions.Add(1)
		o.startWorkers.Go(func() { o.runStart(start, dependencies, restart, report) })
	}
	return starts, nil
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func (o *Orchestrator) setStartup(start *componentStart, state runtime.StartupState, detail string) {
	o.lifecycleMu.Lock()
	start.status = runtime.StartupSnapshot{State: state, Detail: detail}
	o.lifecycleMu.Unlock()
}

func (o *Orchestrator) gateAvailable(dep *componentStart, condition config.DependencyCondition) bool {
	o.lifecycleMu.Lock()
	defer o.lifecycleMu.Unlock()
	if o.starts[dep.name] != dep || o.busy[dep.name] || !o.procMgr.IsRunning(dep.name) {
		return false
	}
	if closed(dep.settled) && dep.gateErr != nil {
		return false
	}
	if condition == config.DependencyStarted {
		return closed(dep.launched)
	}
	return closed(dep.settled) && dep.gateErr == nil
}

func (o *Orchestrator) waitDependencies(ctx context.Context, start *componentStart, deps map[string]*componentStart) error {
	if len(deps) == 0 {
		return ctx.Err()
	}
	conditions := o.cfg.Components[start.name].DependsOn
	// Wait for all prerequisites concurrently so a failure can be reported
	// even while another prerequisite is still starting.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan error, len(deps))
	for name, dep := range deps {
		condition := conditions[name].Condition
		go func() {
			var launched <-chan struct{}
			if condition == config.DependencyStarted {
				launched = dep.launched
			}
			select {
			case <-launched:
			case <-dep.settled:
			case <-ctx.Done():
				results <- ctx.Err()
				return
			}
			if o.gateAvailable(dep, condition) {
				results <- nil
			} else if closed(dep.settled) && dep.gateErr != nil {
				results <- fmt.Errorf("blocked by %w", dep.gateErr)
			} else {
				results <- fmt.Errorf("blocked by %s: process exited or stopped during startup", dep.name)
			}
		}()
	}
	var failure error
	for range deps {
		if err := <-results; err != nil && failure == nil {
			failure = err
			cancel()
		}
	}
	return failure
}

func (o *Orchestrator) launchSelected(start *componentStart, deps map[string]*componentStart, restart bool) (<-chan process.ProcessState, error) {
	ctx := o.workCtx
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if restart && o.needsCleanup(start.name) {
		if err := o.stopComponent(start.name); err != nil {
			return nil, err
		}
	}
	if err := o.waitDependencies(ctx, start, deps); err != nil {
		if !errors.Is(err, context.Canceled) {
			o.setStartup(start, runtime.StartupBlocked, err.Error())
		}
		return nil, err
	}
	select {
	case o.launchSlots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-o.launchSlots }()
	check := func() error {
		for _, name := range slices.Sorted(maps.Keys(deps)) {
			if !o.gateAvailable(deps[name], o.cfg.Components[start.name].DependsOn[name].Condition) {
				err := fmt.Errorf("blocked by %s: dependency became unavailable", name)
				o.setStartup(start, runtime.StartupBlocked, err.Error())
				return err
			}
		}
		return nil
	}
	o.setStartup(start, runtime.StartupLaunching, "")
	if err := check(); err != nil {
		return nil, err
	}
	return o.launch(ctx, start.name, check)
}

func (o *Orchestrator) runStart(start *componentStart, deps map[string]*componentStart, restart bool, report func(error)) {
	defer close(start.done)
	name := start.name
	exit, err := o.launchSelected(start, deps, restart)
	var exited chan struct{}
	var exitState process.ProcessState
	if exit != nil {
		close(start.launched)
		if readiness := o.cfg.Components[name].Readiness; readiness != nil {
			probeCtx, cancelProbe := context.WithCancel(o.workCtx)
			exited = make(chan struct{})
			go func() {
				exitState = <-exit
				close(exited)
				cancelProbe()
			}()
			o.setStartup(start, runtime.StartupChecking, "")
			err = o.checkReadiness(probeCtx, name, *readiness)
			cancelProbe()
			if !o.procMgr.IsRunning(name) {
				<-exited
				if o.workCtx.Err() == nil || exitState == process.Failed {
					err = fmt.Errorf("process exited (%s) before readiness passed", exitState)
				}
			}
		}
	}

	if err != nil {
		err = fmt.Errorf("component %s: %w", name, err)
		start.gateErr = err
		o.lifecycleMu.Lock()
		if start.status.State != runtime.StartupBlocked {
			start.status = runtime.StartupSnapshot{State: runtime.StartupFailed, Detail: err.Error()}
		}
		o.lifecycleMu.Unlock()
	} else if o.cfg.Components[name].Readiness == nil {
		o.setStartup(start, runtime.StartupUnchecked, "")
	} else {
		o.setStartup(start, runtime.StartupReady, "")
	}
	close(start.settled)

	if err != nil {
		if report != nil && !errors.Is(err, context.Canceled) {
			report(err)
		}
		// A launched component canceled by full shutdown is cleaned in
		// dependency order. Before launch, no dependent can have used it.
		if (exit == nil || !errors.Is(err, context.Canceled)) && o.needsCleanup(name) {
			err = errors.Join(err, o.stopComponent(name))
		}
		start.startupErr = err
		if !errors.Is(err, context.Canceled) {
			start.result = err
		}
	}
	close(start.startupDone)
	o.actions.Done()
	if exit == nil {
		return
	}
	if exited != nil {
		<-exited
	} else {
		exitState = <-exit
	}
	if err == nil && exitState == process.Failed {
		failure := fmt.Errorf("component %s failed", name)
		if report != nil {
			report(failure)
		}
		// A concurrent manual stop or full shutdown may already own cleanup.
		start.result = errors.Join(failure, o.cleanupFailedStart(start))
	}
}

func (o *Orchestrator) cleanupFailedStart(start *componentStart) error {
	name := start.name
	o.lifecycleMu.Lock()
	if _, ok := o.cleanup[name]; !ok || o.stopping || o.starts[name] != start || o.busy[name] {
		o.lifecycleMu.Unlock()
		return nil
	}
	o.busy[name] = true
	o.actions.Add(1)
	o.lifecycleMu.Unlock()
	err := o.stopComponent(name)
	o.lifecycleMu.Lock()
	delete(o.busy, name)
	o.lifecycleMu.Unlock()
	o.actions.Done()
	return err
}

// stopSelection reserves the selection against graph starts and other manual
// actions. Automatically included prerequisites are outside a workspace's
// stop selection and can be shared by other workspaces.
func (o *Orchestrator) stopSelection(names []string, single string) error {
	o.lifecycleMu.Lock()
	if o.stopping {
		o.lifecycleMu.Unlock()
		return ErrShuttingDown
	}
	selected := make(map[string]bool, len(names))
	for _, name := range names {
		selected[name] = true
		start := o.starts[name]
		if _, ok := o.components[name]; !ok {
			o.lifecycleMu.Unlock()
			return fmt.Errorf("component %q not found", name)
		}
		if o.busy[name] || (start != nil && !closed(start.startupDone)) {
			o.lifecycleMu.Unlock()
			return fmt.Errorf("component %q lifecycle action already in flight", name)
		}
	}
	for _, name := range o.allComponentNames() {
		start := o.starts[name]
		launching := start != nil && start.status.State == runtime.StartupLaunching
		if selected[name] || (!launching && !o.procMgr.IsRunning(name)) {
			continue
		}
		for _, dep := range slices.Sorted(maps.Keys(o.cfg.Components[name].DependsOn)) {
			if selected[dep] {
				o.lifecycleMu.Unlock()
				return fmt.Errorf("cannot stop %s: active component %s depends on it", dep, name)
			}
		}
	}
	for name := range selected {
		o.busy[name] = true
	}
	o.actions.Add(1)
	o.lifecycleMu.Unlock()
	defer func() {
		o.lifecycleMu.Lock()
		for name := range selected {
			delete(o.busy, name)
		}
		o.lifecycleMu.Unlock()
		o.actions.Done()
	}()

	if single != "" && !o.needsCleanup(single) {
		return fmt.Errorf("%w: %s", process.ErrNotRunning, single)
	}
	err := o.stopInDependencyOrder(names)
	if errors.Is(err, ErrStopUnconfirmed) {
		return err
	}
	for name := range selected {
		o.lifecycleMu.Lock()
		start := o.starts[name]
		o.lifecycleMu.Unlock()
		if start != nil {
			<-start.done
		}
	}
	return err
}

func (o *Orchestrator) stopInDependencyOrder(names []string) error {
	remaining := make(map[string]int, len(names))
	// Keep already-cleaned components in the graph so their dependencies
	// still constrain the order of the remaining cleanup work.
	for _, name := range names {
		remaining[name] = 0
	}
	for name := range remaining {
		for dep := range o.cfg.Components[name].DependsOn {
			if _, ok := remaining[dep]; ok {
				remaining[dep]++
			}
		}
	}
	var errs []error
	slots := make(chan struct{}, maxConcurrentActions)
	var layer []string
	for name, count := range remaining {
		if count == 0 {
			layer = append(layer, name)
		}
	}
	for len(remaining) > 0 {
		if len(layer) == 0 { // Parsed configurations cannot contain cycles.
			layer = slices.Collect(maps.Keys(remaining))
		}
		slices.Sort(layer)
		var wg sync.WaitGroup
		results := make([]error, len(layer))
		for i, name := range layer {
			if !o.needsCleanup(name) {
				continue
			}
			wg.Go(func() {
				slots <- struct{}{}
				defer func() { <-slots }()
				results[i] = o.stopComponent(name)
			})
		}
		wg.Wait()
		errs = append(errs, results...)
		if errors.Is(errors.Join(results...), ErrStopUnconfirmed) {
			break
		}
		for _, name := range layer {
			delete(remaining, name)
		}
		var next []string
		for _, name := range layer {
			for dep := range o.cfg.Components[name].DependsOn {
				if count, ok := remaining[dep]; ok {
					remaining[dep] = count - 1
					if count == 1 {
						next = append(next, dep)
					}
				}
			}
		}
		layer = next
	}
	return errors.Join(errs...)
}
