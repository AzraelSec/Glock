package commands

import (
	"github.com/AzraelSec/glock/cmd/cli/commands/status"
	switchcmd "github.com/AzraelSec/glock/cmd/cli/commands/switch_cmd"
	"github.com/AzraelSec/glock/cmd/cli/commands/tag"
	"github.com/AzraelSec/glock/internal/dependency"
	"github.com/spf13/cobra"
)

func registerGitCommands(root *cobra.Command, dm *dependency.Manager) {
	group := &cobra.Command{
		Use:   "git",
		Short: "Work with Git sources configured in glock.yml",
	}
	group.AddCommand(gitCommands(dm)...)
	root.AddCommand(group)

	for _, cmd := range gitCommands(dm) {
		cmd.Hidden = true
		root.AddCommand(cmd)
	}
}

func gitCommands(dm *dependency.Manager) []*cobra.Command {
	return []*cobra.Command{
		status.NewStatus(dm).Command(),
		switchcmd.New(dm).Command(),
		resetFactory(dm),
		tag.New(dm).Command(),
	}
}
