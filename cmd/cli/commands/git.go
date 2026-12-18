package commands

import (
	"github.com/AzraelSec/glock/cmd/cli/commands/status"
	switchcmd "github.com/AzraelSec/glock/cmd/cli/commands/switch_cmd"
	"github.com/AzraelSec/glock/cmd/cli/commands/tag"
	"github.com/AzraelSec/glock/internal/dependency"
	"github.com/spf13/cobra"
)

func newGitCommand(dm *dependency.Manager) *cobra.Command {
	group := &cobra.Command{
		Use:   "git",
		Short: "Work with Git sources configured in glock.yml",
	}
	group.AddCommand(
		status.NewStatus(dm).Command(),
		switchcmd.New(dm).Command(),
		resetFactory(dm),
		tag.New(dm).Command(),
	)
	return group
}
