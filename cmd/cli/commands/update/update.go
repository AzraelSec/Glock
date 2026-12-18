package update

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"github.com/AzraelSec/glock/cmd/cli/commands/sourceflags"
	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/dependency"
	"github.com/AzraelSec/glock/internal/dir"
	"github.com/spf13/cobra"
)

type updateTarget struct {
	name, path string
	backend    updater
	ignored    bool
	err        error
	directory  chan struct{}
}

type updateResult struct {
	tag      string
	inferred bool
	ignored  bool
}

func updateTargets(project *config.Project) []updateTarget {
	type directoryLock struct {
		info os.FileInfo
		gate chan struct{}
	}

	sources := project.Config.Sources
	var targets []updateTarget
	var directories []directoryLock
	for _, name := range slices.Sorted(maps.Keys(sources)) {
		source := sources[name]
		ignored := source.Updater == ignoreTag
		if source.Type == config.SourceTypeFilesystem && (source.Updater == "" || ignored) {
			continue
		}

		target := updateTarget{name: name, path: source.LocalDir(project.Root), ignored: ignored}
		if !ignored && source.Updater != "" {
			backend, err := matchUpdaterByTag(source.Updater)
			target.backend = backend
			if err != nil && source.Type == config.SourceTypeFilesystem {
				target.err = fmt.Errorf("unsupported updater %q", source.Updater)
			}
		}

		if !ignored && target.err == nil {
			info, err := os.Stat(target.path)
			switch {
			case err != nil:
				target.err = err
			case !info.IsDir():
				target.err = fmt.Errorf("%s is not a directory", target.path)
			default:
				index := slices.IndexFunc(directories, func(directory directoryLock) bool {
					return os.SameFile(info, directory.info)
				})
				if index < 0 {
					index = len(directories)
					directories = append(directories, directoryLock{info: info, gate: make(chan struct{}, 1)})
				}
				target.directory = directories[index].gate
			}
		}
		targets = append(targets, target)
	}
	return targets
}

func (target updateTarget) run(ctx context.Context, out io.Writer) (updateResult, error) {
	if err := ctx.Err(); err != nil {
		return updateResult{}, err
	}
	if target.err != nil || target.ignored {
		return updateResult{ignored: target.ignored}, target.err
	}

	select {
	case target.directory <- struct{}{}:
		defer func() { <-target.directory }()
	case <-ctx.Done():
		return updateResult{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return updateResult{}, err
	}

	backend := target.backend
	inferred := backend == nil
	if inferred {
		directory, err := dir.NewDirectory(target.path)
		if err != nil {
			return updateResult{}, err
		}
		backend, err = inferUpdater(directory)
		if err != nil {
			return updateResult{}, err
		}
	}
	return updateResult{tag: backend.Tag(), inferred: inferred}, backend.Update(ctx, out, target.path)
}

func NewCommand(dm *dependency.Manager) *cobra.Command {
	var output, disableTui bool
	var filter *sourceflags.Filter

	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update dependencies for Git and opted-in filesystem sources",
		Long: "Update dependencies for Git sources and filesystem sources with an explicit updater.\n" +
			"Git sources can infer an updater from dependency files. Set updater to _ignore_ to skip a source.",
		PreRunE: func(cmd *cobra.Command, args []string) error {
			if output && !disableTui {
				return fmt.Errorf("--output requires --disableTui")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			project, err := dm.LoadProject()
			if err != nil {
				return err
			}
			project, err = filter.Select(project, func(source config.Source) string {
				if source.Updater == ignoreTag && (filter.HasIncludes() || source.Type == config.SourceTypeFilesystem) {
					return "updater is set to _ignore_"
				}
				if source.Type == config.SourceTypeFilesystem {
					if source.Updater == "" {
						return "filesystem sources require an explicit updater"
					}
					if filter.HasIncludes() {
						if _, err := matchUpdaterByTag(source.Updater); err != nil {
							return fmt.Sprintf("unsupported updater %q", source.Updater)
						}
					}
				}
				return ""
			})
			if err != nil {
				return err
			}
			targets := updateTargets(project)
			if !slices.ContainsFunc(targets, func(target updateTarget) bool { return !target.ignored }) {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "No sources opted in to dependency updates.")
				return err
			}

			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			if disableTui {
				return runCLI(ctx, cmd, targets, output)
			}
			return runTUI(ctx, cancel, cmd, targets)
		},
	}

	filter = sourceflags.Bind(cmd)
	cmd.Flags().BoolVarP(&output, "output", "o", false, "Print updater output to stdout (requires --disableTui)")
	cmd.Flags().BoolVar(&disableTui, "disableTui", false, "Disable TUI")
	return cmd
}
