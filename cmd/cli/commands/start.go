package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/dependency"
	"github.com/AzraelSec/glock/internal/engine"
	"github.com/AzraelSec/glock/internal/log"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

func selectedComponents(cfg *config.Config, components, workspaces []string) ([]string, error) {
	selected := make(map[string]struct{})
	switch {
	case len(components) > 0:
		for _, name := range components {
			if _, ok := cfg.Components[name]; !ok {
				return nil, fmt.Errorf("--components: unknown component %q", name)
			}
			selected[name] = struct{}{}
		}
	case len(workspaces) > 0:
		for _, name := range workspaces {
			members, ok := cfg.Workspaces[name]
			if !ok {
				return nil, fmt.Errorf("--workspaces: unknown workspace %q", name)
			}
			for _, member := range members {
				selected[member] = struct{}{}
			}
		}
	default:
		return slices.Sorted(maps.Keys(cfg.Components)), nil
	}
	return slices.Sorted(maps.Keys(selected)), nil
}

var errOutputDrainTimeout = errors.New("output incomplete: terminal writer did not drain before shutdown")

func startFactory(dm *dependency.Manager) *cobra.Command {
	var components, workspaces []string
	cmd := &cobra.Command{Use: "start", Short: "Start the development stack 🚀", RunE: func(cmd *cobra.Command, args []string) error {
		project, err := dm.LoadProject()
		if err != nil {
			return err
		}
		names, err := selectedComponents(project.Config, components, workspaces)
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		cmd.SilenceErrors = false
		if err := runStart(ctx, project, names, cmd.OutOrStdout(), cmd.ErrOrStderr()); err != nil {
			// Cobra's synchronous error write could block on the same terminal pipe.
			cmd.SilenceErrors = errors.Is(err, errOutputDrainTimeout)
			return err
		}
		fmt.Fprintln(cmd.OutOrStdout(), color.GreenString("Execution completed"))
		return nil
	}}
	cmd.Flags().StringArrayVar(&components, "components", nil, "component key to start (repeatable)")
	cmd.Flags().StringArrayVar(&workspaces, "workspaces", nil, "workspace to start (repeatable, ignored with --components)")
	return cmd
}

// startOutput tracks an unfinished line on a single output destination.
type startOutput struct {
	dest    io.Writer
	owner   string
	writer  *log.TagStreamWriter
	partial bool
}

func (o *startOutput) endLine() error {
	if !o.partial {
		return nil
	}
	o.partial = false
	_, err := io.WriteString(o.writer, "\n")
	return err
}

func (o *startOutput) write(owner, name, text string, newline bool) error {
	if o.writer == nil || o.owner != owner {
		if err := o.endLine(); err != nil {
			return err
		}
		o.owner = owner
		o.writer = log.NewTagStreamWriter(name, o.dest)
	}
	if newline {
		text += "\n"
	}
	if text == "" {
		return nil
	}
	_, err := io.WriteString(o.writer, text)
	o.partial = !newline
	return err
}

func runStart(ctx context.Context, project *config.Project, names []string, stdout, stderr io.Writer) (err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	run := engine.StartRun(ctx, project, names)
	outputErrors := make(chan error, 1)
	outputDone := make(chan struct{})
	go func() {
		defer close(outputDone)
		out := startOutput{dest: stdout}
		errOut := startOutput{dest: stderr}
		failed := false
		reportErr := func(e error) {
			if !failed {
				failed = true
				outputErrors <- e
				cancel()
			}
		}
		writeStatus := func(message string) {
			if !failed {
				if err := errOut.endLine(); err != nil {
					reportErr(err)
					return
				}
				if _, err := fmt.Fprintln(stderr, message); err != nil {
					reportErr(err)
				}
			}
		}
		var added []string
		showStartup := false
		for _, name := range run.Components {
			c := project.Config.Components[name]
			showStartup = showStartup || c.Readiness != nil || len(c.DependsOn) > 0
			if !slices.Contains(names, name) {
				added = append(added, name)
			}
		}
		if len(added) > 0 {
			writeStatus("[glock] including dependencies: " + strings.Join(added, ", "))
		}
		reports, lines, startup := run.Failures, run.Output, run.Startup
		for reports != nil || lines != nil || startup != nil {
			select {
			case err, ok := <-startup:
				startup = nil
				if ok && err == nil && showStartup {
					for _, name := range run.Components {
						status := "started (no readiness check)"
						if project.Config.Components[name].Readiness != nil {
							status = "ready (check passed)"
						}
						writeStatus(fmt.Sprintf("[glock] %s: %s", name, status))
					}
					writeStatus("[glock] stack startup complete")
				}
			case e, ok := <-reports:
				if !ok {
					reports = nil
					continue
				}
				writeStatus(e.Error())
			case line, ok := <-lines:
				if !ok {
					lines = nil
					continue
				}
				if line.Truncated || failed {
					continue
				}
				dest := &out
				if line.Stream == "stderr" {
					dest = &errOut
				}
				if e := dest.write(line.Kind+":"+line.Name, line.Name, line.Line, line.Newline); e != nil {
					reportErr(e)
				}
			}
		}
		loss := run.OutputLoss()
		if !failed && (loss.DroppedChunks > 0 || loss.TruncatedDrains > 0) {
			writeStatus(fmt.Sprintf("[glock] warning: output incomplete (%d chunks dropped, %d pipe drains truncated)", loss.DroppedChunks, loss.TruncatedDrains))
		}
	}()
	err = run.Wait()
	select {
	case <-outputDone:
	case <-time.After(2 * time.Second):
		err = errors.Join(err, errOutputDrainTimeout)
	}
	select {
	case e := <-outputErrors:
		return errors.Join(err, e)
	default:
		return err
	}
}
