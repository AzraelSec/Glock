package update

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/AzraelSec/glock/internal/runner"
	"github.com/AzraelSec/glock/internal/ui"
	"github.com/spf13/cobra"
)

type synchronizedOutput struct {
	mu  sync.Mutex
	out io.Writer
}

func (w *synchronizedOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.Write(p)
}

func runCLI(ctx context.Context, cmd *cobra.Command, targets []updateTarget, output bool) error {
	var updaterOut io.Writer
	if output {
		updaterOut = cmd.OutOrStdout()
		if _, ok := updaterOut.(*os.File); !ok {
			updaterOut = &synchronizedOutput{out: updaterOut}
		}
	}
	results := runner.Run(func(target updateTarget) (updateResult, error) {
		return target.run(ctx, updaterOut)
	}, targets)

	var lines []string
	for i, target := range targets {
		result := results[i]
		switch {
		case result.Error != nil:
			line := fmt.Sprintf("⛔ %s: %s", target.name, ui.RED.Render(result.Error.Error()))
			if output {
				if _, err := fmt.Fprintln(cmd.ErrOrStderr(), line); err != nil {
					return err
				}
			} else {
				lines = append(lines, line)
			}
		case output:
		case result.Res.ignored:
			lines = append(lines, "🫥 "+ui.STRIKE.Render(target.name+": ignored"))
		default:
			selection := "configured"
			if result.Res.inferred {
				selection = "inferred"
			}
			lines = append(lines, fmt.Sprintf("✅ %s [%s] %s: %s", target.name,
				ui.YELLOW.Render(result.Res.tag), ui.YELLOW.Render("("+selection+")"),
				ui.GREEN.Render("dependencies updated successfully!")))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	_, err := fmt.Fprintln(cmd.OutOrStdout(), strings.Join(lines, "\n"))
	return err
}
