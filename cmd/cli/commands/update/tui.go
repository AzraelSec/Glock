package update

import (
	"context"
	"errors"

	"github.com/AzraelSec/glock/internal/ui"
	"github.com/spf13/cobra"
)

func runTUI(ctx context.Context, cancel context.CancelFunc, cmd *cobra.Command, targets []updateTarget) error {
	tasks := make([]ui.Task, 0, len(targets))
	for _, target := range targets {
		tasks = append(tasks, ui.Task{Name: target.name, Run: func() ui.Result {
			result, err := target.run(ctx, nil)
			switch {
			case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
				return ui.Result{Outcome: ui.Canceled, Label: "Canceled"}
			case err != nil:
				return ui.Result{Outcome: ui.Failure, Label: "Failed", Detail: err.Error()}
			case result.ignored:
				return ui.Result{Outcome: ui.Skipped, Label: "Skipped", Detail: "Updater disabled in config"}
			}

			source := "configured"
			if result.inferred {
				source = "inferred"
			}
			return ui.Result{Label: "Updated", Detail: result.tag + " (" + source + ")"}
		}})
	}

	return (ui.Batch{
		Title: "Dependency updates", Activity: "Updating sources",
		Tasks: tasks, Cancel: cancel, ExpandFailures: true,
	}).Run(ctx, cmd.InOrStdin(), cmd.OutOrStdout())
}
