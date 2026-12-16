package commands

import (
	"io"
	"os"

	"github.com/AzraelSec/glock/cmd/cli/commands/config_cmd"
	"github.com/AzraelSec/glock/cmd/cli/commands/init_cmd"
	"github.com/AzraelSec/glock/cmd/cli/commands/update"
	"github.com/AzraelSec/glock/internal/dependency"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

const (
	CONFIG_PATH_ENV       = "GLOCK_CONFIG_PATH"
	CONFIG_FILE_NAME      = "glock.yml"
	MAX_CONFIG_FILE_DEPTH = 20
)

// Version is set by the linker for Make and GoReleaser builds.
var Version = "dev"

type RedWriter struct {
	output io.Writer
}

func (w RedWriter) Write(p []byte) (n int, err error) {
	return color.New(color.FgHiRed).Fprint(w.output, string(p))
}

func newRootCommand(dm *dependency.Manager) *cobra.Command {
	root := &cobra.Command{
		Use:          "glock",
		Short:        "Shooting flies with a bazooka \U0001f680",
		SilenceUsage: true,
		Version:      Version,
	}
	root.AddCommand(
		config_cmd.NewCommand(dm),
		startFactory(dm),
		init_cmd.New(dm).Command(),
		update.NewCommand(dm),
	)
	registerGitCommands(root, dm)
	return root
}

func ExecuteRoot() {
	root := newRootCommand(dependency.NewManager())
	root.SetErr(RedWriter{os.Stderr})
	if err := root.Execute(); err != nil {
		os.Exit(1)
	}
}
