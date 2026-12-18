package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"syscall"
	"time"

	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/process"
)

var readinessHTTP = &http.Client{
	Transport:     &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (o *Orchestrator) checkReadiness(parent context.Context, name string, readiness config.Readiness) error {
	ctx, cancel := context.WithTimeout(parent, readiness.Timeout)
	defer cancel()
	var lastErr error
	for ctx.Err() == nil {
		select {
		case o.probeSlots <- struct{}{}:
		case <-ctx.Done():
			continue
		}
		if ctx.Err() != nil {
			<-o.probeSlots
			break
		}
		attempt, cancelAttempt := context.WithTimeout(ctx, readiness.AttemptTimeout)
		lastErr = o.probe(attempt, name, readiness)
		attemptErr := attempt.Err()
		cancelAttempt()
		<-o.probeSlots
		if lastErr == nil {
			if attemptErr == nil && ctx.Err() == nil {
				return nil
			}
			lastErr = attemptErr
		}

		timer := time.NewTimer(readiness.Interval)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
		}
	}
	if err := parent.Err(); err != nil {
		return err
	}
	if lastErr == nil {
		return fmt.Errorf("readiness timed out after %s before a check could run", readiness.Timeout)
	}
	return fmt.Errorf("readiness timed out after %s (last check: %v)", readiness.Timeout, lastErr)
}

func (o *Orchestrator) probe(ctx context.Context, name string, readiness config.Readiness) error {
	switch {
	case readiness.HTTP != "":
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, readiness.HTTP, nil)
		if err != nil {
			return err
		}
		res, err := readinessHTTP.Do(req)
		if err != nil {
			return err
		}
		_ = res.Body.Close()
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			return fmt.Errorf("HTTP %d", res.StatusCode)
		}
		return nil
	case readiness.TCP != "":
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", readiness.TCP)
		if err != nil {
			return err
		}
		return conn.Close()
	default:
		cfg := o.cfg.Components[name]
		dir := cfg.ExecutionDir(o.cfg.Sources, o.rootDir)
		p, ok := o.procMgr.Get(name)
		if !ok {
			return process.ErrNotRunning
		}
		probe, err := process.NewOSProcess(readiness.Exec, dir, p.Env, process.NewRingOutput(1))
		if err != nil {
			return err
		}
		select {
		case <-probe.ExitChan():
		case <-ctx.Done():
			// A completed probe has a usable result even if its output
			// is still draining when the deadline fires.
			select {
			case <-probe.ExitChan():
			default:
				if err := probe.SendSignal(syscall.SIGKILL); err != nil {
					select {
					case <-probe.ExitChan():
					default:
						return errors.Join(ctx.Err(), err)
					}
				}
				<-probe.ExitChan()
				return ctx.Err()
			}
		}
		if code := probe.ExitCode(); code != 0 {
			return fmt.Errorf("readiness command exited with code %d", code)
		}
		return nil
	}
}
