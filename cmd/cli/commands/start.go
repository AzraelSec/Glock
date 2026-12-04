package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"sort"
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

func selectedComponents(cfg *config.Config, repos []string) ([]string, error) {
	selected := map[string]bool{}
	for _, name := range repos {
		src, ok := cfg.Sources[name]
		if !ok || src.Type != config.SourceTypeGitHub {
			return nil, fmt.Errorf("unknown Git source %q in --repos", name)
		}
		selected[name] = true
	}
	names := []string{}
	for name, c := range cfg.Components {
		if len(repos) == 0 || (c.Source != nil && selected[*c.Source]) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(repos) > 0 && len(names) == 0 {
		return nil, errors.New("selected Git sources have no runnable components")
	}
	return names, nil
}

var errOutputDrainTimeout = errors.New("output incomplete: terminal writer did not drain before shutdown")

func startFactory(dm *dependency.Manager) *cobra.Command {
	var repos []string
	cmd := &cobra.Command{Use: "start", Short: "Start the development stack 🚀", RunE: func(cmd *cobra.Command, args []string) error {
		project, err := dm.LoadProject()
		if err != nil {
			return err
		}
		names, err := selectedComponents(project.Config, repos)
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
	cmd.Flags().StringArrayVarP(&repos, "repos", "r", nil, "list of repository you want to start")
	return cmd
}

func runStart(ctx context.Context, project *config.Project, names []string, stdout, stderr io.Writer) (err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	run := engine.StartRun(ctx, project, names)
	outputErrors := make(chan error, 1)
	outputDone := make(chan struct{})
	go func() {
		defer close(outputDone)
		writers := map[string]*log.TagStreamWriter{}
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
				key := line.Kind + ":" + line.Name + ":" + line.Stream
				writer := writers[key]
				if writer == nil {
					dest := stdout
					if line.Stream == "stderr" {
						dest = stderr
					}
					writer = log.NewTagStreamWriter(line.Name, dest)
					writers[key] = writer
				}
				text := line.Line
				if line.Newline {
					text += "\n"
				}
				if _, e := fmt.Fprint(writer, text); e != nil {
					reportErr(e)
				}
			}
		}
		loss := run.OutputLoss()
		if !failed && (loss.DroppedChunks > 0 || loss.TruncatedDrains > 0) {
			_, e := fmt.Fprintf(stderr, "[glock] warning: output incomplete (%d chunks dropped, %d pipe drains truncated)\n", loss.DroppedChunks, loss.TruncatedDrains)
			if e != nil {
				reportErr(e)
			}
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
