package status

import (
	"github.com/AzraelSec/glock/cmd/cli/commands/sourceflags"
	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/dependency"
	"github.com/AzraelSec/glock/internal/dir"
	"github.com/AzraelSec/glock/internal/git"
	"github.com/spf13/cobra"
)

type statusOutputPayload struct {
	branch              string
	dirty               bool
	remoteDiff          bool
	upstreamUnavailable bool
}

type status struct {
	dm *dependency.Manager
	g  git.Git
}

func (s *status) statusRepo(gr git.Repo) (statusOutputPayload, error) {
	res := statusOutputPayload{}

	if !dir.DirExists(gr.Path) {
		return res, config.ErrRepoNotFound
	}

	status, err := s.g.Status(gr)
	if err != nil {
		return res, err
	}
	diff, diffErr := s.g.DiffersFromRemote(gr)

	res.branch = string(status.Branch)
	res.dirty = status.Change
	res.remoteDiff = diff
	res.upstreamUnavailable = diffErr != nil

	return res, nil
}

func NewStatus(dm *dependency.Manager) *status {
	return &status{dm: dm}
}

func (s *status) Command() *cobra.Command {
	var filter *sourceflags.Filter
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the current branch and Git status for each repository",
		RunE: func(cmd *cobra.Command, args []string) error {
			project, err := s.dm.LoadProject()
			if err != nil {
				return err
			}
			cm, err := filter.Repositories(project, sourceflags.GitOnly)
			if err != nil {
				return err
			}
			g, err := s.dm.GetGit()
			if err != nil && len(cm.Repos) != 0 {
				return err
			}
			service := status{g: g}
			return service.runTui(cmd, cm.Repos)
		},
	}
	filter = sourceflags.Bind(cmd)
	return cmd
}
