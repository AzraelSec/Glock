package engine

import (
	"context"
	"errors"
	"slices"

	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/orchestrator"
	"github.com/AzraelSec/glock/internal/process"
	"github.com/AzraelSec/glock/internal/runtime"
)

// Run owns one batch execution. Output is available from initialization through
// cleanup. Wait succeeds on a clean interrupt and retains component and cleanup failures.
type Run struct {
	Output     <-chan process.OutputLine
	Startup    <-chan error
	Components []string
	Failures   <-chan error
	done       chan struct{}
	err        error
	stats      *outputStats
}

func (r *Run) Wait() error { <-r.done; return r.err }
func (r *Run) OutputLoss() runtime.OutputLoss {
	return runtime.OutputLoss{DroppedChunks: r.stats.dropped.Load(), TruncatedDrains: r.stats.truncated.Load()}
}

func StartRun(ctx context.Context, project *config.Project, names []string) *Run {
	// Shutdown hooks still produce output after ctx is canceled.
	orch, stats, lines := streamingProject(context.Background(), project)
	names = slices.Clone(names)
	slices.Sort(names)
	plan, planErr := orch.PlanComponents(names)
	reports := make(chan error, len(plan))
	startup := make(chan error, 1)
	r := &Run{Output: lines, Startup: startup, Components: plan, Failures: reports, done: make(chan struct{}), stats: stats}
	go func() {
		defer close(r.done)
		defer close(lines)
		defer close(reports)
		defer close(startup)
		if planErr != nil {
			r.err = errors.Join(planErr, orch.Close())
			return
		}
		r.err = supervise(ctx, orch, names, startup, reports)
	}()
	return r
}

func supervise(ctx context.Context, orch *orchestrator.Orchestrator, names []string, startup chan<- error, reports chan<- error) (err error) {
	// Cancellation requests shutdown immediately, including during startup.
	stopWatcher := context.AfterFunc(ctx, func() { _ = orch.Stop() })
	defer func() {
		stopWatcher()
		err = errors.Join(err, orch.Close())
	}()
	if ctx.Err() != nil {
		return nil
	}
	if err := orch.StartBatch(); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, orchestrator.ErrShuttingDown) {
			return nil
		}
		return err
	}
	starts, err := orch.StartComponents(names, func(err error) { reports <- err })
	if errors.Is(err, orchestrator.ErrShuttingDown) {
		return nil
	}
	if err != nil {
		return err
	}
	startup <- starts.WaitStartup()
	return starts.WaitExit()
}
