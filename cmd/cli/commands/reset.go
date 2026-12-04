package commands

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"

	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/dependency"
	"github.com/AzraelSec/glock/internal/dir"
	"github.com/AzraelSec/glock/internal/git"
	"github.com/AzraelSec/glock/internal/log"
	"github.com/AzraelSec/glock/internal/routine"
	"github.com/AzraelSec/glock/internal/ui"
	"github.com/spf13/cobra"
)

type resetInputPayload struct {
	skipPull  bool
	skipDirty bool
	gitRepo   git.Repo
	report    func(ui.LivePhase, string)
}

func resetRepo(g git.Git, payload resetInputPayload) (skipped bool, err error) {
	repo := payload.gitRepo
	if payload.skipDirty {
		payload.report(ui.LiveChecking, "Checking working tree")
		dirty, err := g.HasChanges(repo)
		if err != nil {
			return false, fmt.Errorf("check working tree: %w", err)
		}
		if dirty {
			return true, nil
		}
	}

	payload.report(ui.LiveSwitching, "")
	detachedAtTag, err := g.SwitchToConfiguredRef(repo)
	if err != nil {
		return false, fmt.Errorf("switch to %q: %w", repo.Refs, err)
	}
	if detachedAtTag {
		payload.report(ui.LiveReset, "Detached at tag")
		return false, nil
	}
	if payload.skipPull {
		payload.report(ui.LiveReset, "Pull skipped")
		return false, nil
	}

	payload.report(ui.LivePulling, "")
	if err := g.PullForReset(repo); err != nil {
		return false, fmt.Errorf("pull branch %q: %w", repo.Refs, err)
	}
	payload.report(ui.LiveReset, "")
	return false, nil
}

type resetResult struct {
	skipped bool
	err     error
}

type resetLocation struct {
	commonDir        os.FileInfo
	checkoutAncestry []os.FileInfo
}

func (l resetLocation) contains(other resetLocation) bool {
	return slices.ContainsFunc(other.checkoutAncestry, func(dir os.FileInfo) bool {
		return os.SameFile(l.checkoutAncestry[0], dir)
	})
}

func resetRepositories(g git.Git, targets []config.LiveRepo, report func(int, ui.LivePhase, string), reset func(git.Repo, func(ui.LivePhase, string)) (bool, error)) []resetResult {
	results := make([]resetResult, len(targets))
	locations := make([]resetLocation, len(targets))
	for i, target := range targets {
		locations[i], results[i].err = locateResetRepository(g, target.GitConfig)
		if err := results[i].err; err != nil {
			report(i, ui.LiveFailed, ui.ErrorDetail(err))
		}
	}

	groups := resetRepositoryGroups(locations)
	for _, group := range groups {
		for j, i := range group[1:] {
			report(i, ui.LiveWaiting, "Waiting for "+targets[group[j]].Name)
		}
	}
	var wg sync.WaitGroup
	for _, group := range groups {
		wg.Go(func() {
			for _, i := range group {
				skipped, err := reset(targets[i].GitConfig, func(phase ui.LivePhase, detail string) {
					report(i, phase, detail)
				})
				results[i] = resetResult{skipped: skipped, err: err}
				switch {
				case err != nil:
					report(i, ui.LiveFailed, ui.ErrorDetail(err))
				case skipped:
					report(i, ui.LiveSkipped, "Working tree has changes")
				}
			}
		})
	}
	wg.Wait()
	return results
}

func resetRepositoryGroups(locations []resetLocation) [][]int {
	var groups [][]int
	grouped := make([]bool, len(locations))
	for i, location := range locations {
		if grouped[i] || location.commonDir == nil {
			continue
		}
		group := []int{i}
		grouped[i] = true
		for next := 0; next < len(group); next++ {
			member := locations[group[next]]
			for j, candidate := range locations {
				if grouped[j] || candidate.commonDir == nil {
					continue
				}
				if os.SameFile(member.commonDir, candidate.commonDir) || member.contains(candidate) || candidate.contains(member) {
					group = append(group, j)
					grouped[j] = true
				}
			}
		}
		slices.Sort(group)
		groups = append(groups, group)
	}
	return groups
}

func locateResetRepository(g git.Git, repo git.Repo) (resetLocation, error) {
	if !dir.DirExists(repo.Path) {
		return resetLocation{}, config.ErrRepoNotFound
	}
	commonPath, err := g.CommonDir(repo)
	if err != nil {
		return resetLocation{}, fmt.Errorf("locate Git common directory: %w", err)
	}
	commonDir, err := os.Stat(commonPath)
	if err != nil {
		return resetLocation{}, err
	}
	path, err := filepath.EvalSymlinks(repo.Path)
	if err != nil {
		return resetLocation{}, fmt.Errorf("resolve checkout path: %w", err)
	}

	location := resetLocation{commonDir: commonDir}
	for {
		info, err := os.Stat(path)
		if err != nil {
			return resetLocation{}, err
		}
		location.checkoutAncestry = append(location.checkoutAncestry, info)
		parent := filepath.Dir(path)
		if parent == path {
			return location, nil
		}
		path = parent
	}
}

func resetTargets(repos []config.LiveRepo, exclude []string) ([]config.LiveRepo, error) {
	if len(exclude) == 0 {
		return repos, nil
	}
	excluded := make(map[string]bool, len(exclude))
	for _, name := range exclude {
		excluded[name] = false
	}
	targets := make([]config.LiveRepo, 0, len(repos))
	for _, repo := range repos {
		if _, skip := excluded[repo.Name]; skip {
			excluded[repo.Name] = true
			continue
		}
		targets = append(targets, repo)
	}
	for _, name := range exclude {
		if !excluded[name] {
			return nil, fmt.Errorf("unknown Git source %q in --exclude", name)
		}
	}
	return targets, nil
}

func resetFactory(dm *dependency.Manager) *cobra.Command {
	var exclude []string
	var skipPull, skipDirty bool
	cmd := &cobra.Command{
		Use:   "reset",
		Short: "Switch to each configured branch or tag and pull branch changes",
		RunE: func(cmd *cobra.Command, args []string) error {
			g, err := dm.GetGit()
			if err != nil {
				return err
			}
			cm, err := dm.GetConfigManager()
			if err != nil {
				return err
			}

			targets, err := resetTargets(cm.Repos, exclude)
			if err != nil {
				return err
			}
			if len(targets) == 0 {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "No repositories selected for reset.")
				return err
			}
			out := cmd.OutOrStdout()
			interactive := ui.IsInteractive(cmd.InOrStdin(), out)
			run := func(report func(int, ui.LivePhase, string)) error {
				if !skipDirty && !routine.AllClean(targets, g) {
					return errors.New("some of the repositories are not clean - it's not safe to switch (use --skip-dirty to reset only clean repositories)")
				}
				results := resetRepositories(g, targets, report, func(repo git.Repo, report func(ui.LivePhase, string)) (bool, error) {
					return resetRepo(g, resetInputPayload{skipPull: skipPull, skipDirty: skipDirty, gitRepo: repo, report: report})
				})
				var failures []error
				for i, repo := range targets {
					result := results[i]
					switch {
					case result.err != nil:
						failure := fmt.Errorf("%s: %w", repo.Name, result.err)
						if exitErr, ok := errors.AsType[*exec.ExitError](result.err); interactive && ok {
							if stderr := ui.SingleLine(string(exitErr.Stderr)); stderr != "" {
								failure = fmt.Errorf("%w · %s", failure, stderr)
							}
						}
						failures = append(failures, failure)
					case interactive:
					case result.skipped:
						fmt.Fprintf(out, "[%s] Skipped (working tree has changes)\n", repo.Name)
					default:
						log.NewRepoLogger(out, repo.Name).Success("Came back home 🏠")
					}
				}
				return errors.Join(failures...)
			}

			if !interactive {
				return run(func(int, ui.LivePhase, string) {})
			}
			rows := make([]ui.LiveRow, len(targets))
			for i, repo := range targets {
				rows[i] = ui.LiveRow{Source: repo.Name, Target: string(repo.GitConfig.Refs)}
			}
			return ui.RunLiveTable(out, rows, run)
		},
	}

	cmd.Flags().BoolVarP(&skipPull, "skip-pull", "s", false, "Skip pulling changes for branches")
	cmd.Flags().BoolVar(&skipDirty, "skip-dirty", false, "Skip repositories with working tree changes")
	cmd.Flags().StringSliceVar(&exclude, "exclude", nil, "Exclude Git sources by config key (repeatable or comma-separated)")

	return cmd
}
