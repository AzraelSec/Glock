package switchcmd

import (
	"errors"
	"fmt"
	"io"

	"github.com/AzraelSec/glock/cmd/cli/commands/sourceflags"
	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/dependency"
	"github.com/AzraelSec/glock/internal/dir"
	"github.com/AzraelSec/glock/internal/git"
	"github.com/AzraelSec/glock/internal/routine"
	"github.com/AzraelSec/glock/internal/ui"
	"github.com/spf13/cobra"
)

type switchGit struct {
	repos     []config.LiveRepo
	skipDirty bool
	git.Git
}

type switchInputPayload struct {
	gitRepo      git.Repo
	targetBranch string
	force        bool
}

func (sg *switchGit) switchRepo(payload switchInputPayload) error {
	if !dir.DirExists(payload.gitRepo.Path) {
		return config.ErrRepoNotFound
	}

	if err := sg.Fetch(payload.gitRepo); err != nil {
		return err
	}

	return sg.Switch(
		payload.gitRepo,
		git.BranchName(payload.targetBranch),
		payload.force,
	)
}

func (sg *switchGit) runSwitch(cmd *cobra.Command, in io.Reader, branch string, force bool, plan []branchImpact) error {
	reviewed := plan != nil
	if !reviewed {
		plan = make([]branchImpact, 0, len(sg.repos))
		for _, repo := range sg.repos {
			plan = append(plan, branchImpact{repo: repo, kind: eligible})
		}
	}
	tasks := make([]ui.Task, 0, len(plan))
	for _, impact := range plan {
		repo := impact.repo
		tasks = append(tasks, ui.Task{Name: repo.Name, Run: func() ui.Result {
			if impact.kind == unavailable {
				return ui.Result{Outcome: ui.Failure, Label: "Unavailable", Detail: impact.detail}
			}
			if impact.kind == dirtySkipped {
				return ui.Result{Outcome: ui.Skipped, Label: "Skipped", Detail: impact.detail}
			}
			if reviewed {
				status, err := sg.Status(repo.GitConfig)
				if err != nil {
					return ui.Result{Outcome: ui.Failure, Label: "Unavailable", Detail: ui.ErrorDetail(err)}
				}
				if status.Change && sg.skipDirty {
					return ui.Result{Outcome: ui.Skipped, Label: "Skipped", Detail: "working tree has local changes"}
				}
				if status.Change && !force {
					return ui.Result{Outcome: ui.Failure, Label: "Unavailable", Detail: "working tree has local changes"}
				}
				if status.Branch == git.BranchName(branch) && !status.Change {
					return ui.Result{Outcome: ui.Skipped, Label: "Already on branch"}
				}
			}
			if !reviewed && sg.skipDirty {
				dirty, err := sg.HasChanges(repo.GitConfig)
				if err != nil {
					return ui.Result{Outcome: ui.Failure, Label: "Unavailable", Detail: ui.ErrorDetail(err)}
				}
				if dirty {
					return ui.Result{Outcome: ui.Skipped, Label: "Skipped", Detail: "working tree has local changes"}
				}
			}
			err := sg.switchRepo(switchInputPayload{gitRepo: repo.GitConfig, targetBranch: branch, force: force})
			switch {
			case errors.Is(err, git.ErrInvalidReference):
				return ui.Result{Outcome: ui.Skipped, Label: "Skipped", Detail: "Branch unavailable"}
			case err != nil:
				return ui.Result{Outcome: ui.Failure, Label: "Failed", Detail: ui.ErrorDetail(err)}
			default:
				return ui.Result{Label: "Switched"}
			}
		}})
	}

	return (ui.Batch{
		Title: "Switch to " + branch, Activity: "Switching repositories",
		Empty: "No repositories to switch.", Tasks: tasks,
	}).Run(cmd.Context(), in, cmd.OutOrStdout())
}

type switchCmd struct {
	dm *dependency.Manager
}

func New(dm *dependency.Manager) *switchCmd {
	return &switchCmd{dm: dm}
}

func (s *switchCmd) Command() *cobra.Command {
	var force, skipDirty bool
	var filter *sourceflags.Filter

	cmd := &cobra.Command{
		Use:   "switch [branch]",
		Short: "Switch repositories to a branch",
		RunE: func(cmd *cobra.Command, args []string) error {
			project, err := s.dm.LoadProject()
			if err != nil {
				return err
			}
			cm, err := filter.Repositories(project, sourceflags.GitOnly)
			if err != nil {
				return err
			}
			if len(cm.Repos) == 0 {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "No repositories to switch.")
				return err
			}
			g, err := s.dm.GetGit()
			if err != nil {
				return err
			}
			if !force && !skipDirty && !routine.AllClean(cm.Repos, g) {
				return errors.New("some of the repositories are not clean - it's not safe to switch")
			}

			sg := &switchGit{repos: cm.Repos, Git: g, skipDirty: skipDirty}
			if len(args) > 0 {
				return sg.runSwitch(cmd, nil, args[0], force, nil)
			}
			return sg.runPicker(cmd, force)
		},
	}

	filter = sourceflags.Bind(cmd)
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Force the switch even if some changes exist")
	cmd.Flags().BoolVar(&skipDirty, "skip-dirty", false, "Skip repositories with working tree changes")
	cmd.MarkFlagsMutuallyExclusive("force", "skip-dirty")

	return cmd
}
