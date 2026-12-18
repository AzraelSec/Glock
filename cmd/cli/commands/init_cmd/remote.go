package init_cmd

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/AzraelSec/glock/cmd/cli/commands/sourceflags"
	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/dependency"
	"github.com/AzraelSec/glock/internal/dir"
	"github.com/AzraelSec/glock/internal/git"
	"github.com/AzraelSec/glock/internal/log"
	"github.com/AzraelSec/glock/internal/runner"
	"github.com/spf13/cobra"
)

const maxRemoteConfigBytes = 1 << 20

func downloadConfig(url, targetDir string, filter *sourceflags.Filter) (*config.ConfigManager, []byte, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("download config: HTTP %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxRemoteConfigBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > maxRemoteConfigBytes {
		return nil, nil, fmt.Errorf("download config: response exceeds %d bytes", maxRemoteConfigBytes)
	}
	targetDir, err = filepath.Abs(targetDir)
	if err != nil {
		return nil, nil, err
	}
	finalPath := filepath.Join(targetDir, config.ConfigFileName)
	cfg, err := config.ParseConfig(raw)
	if err != nil {
		return nil, nil, err
	}
	cm, err := filter.Repositories(&config.Project{Config: cfg, Root: targetDir, Path: finalPath}, sourceflags.GitOnly)
	if err != nil {
		return nil, nil, err
	}
	return cm, raw, nil
}

func publishConfig(finalPath string, raw []byte) error {
	targetDir := filepath.Dir(finalPath)
	if !dir.DirExists(targetDir) {
		if err := os.MkdirAll(targetDir, 0755); err != nil {
			return err
		}
	}
	file, err := os.CreateTemp(targetDir, ".glock-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(raw)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	// Link publishes the completed file and fails if the destination exists.
	if err := os.Link(file.Name(), finalPath); err != nil {
		return err
	}
	return nil
}

func remoteCommand(dm *dependency.Manager) *cobra.Command {
	var filter *sourceflags.Filter
	cmd := &cobra.Command{
		Use:   "remote",
		Short: "Use a remote configuration (via URL) to clone the configured repos",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			dirPath := "./"
			if len(args) == 2 {
				dirPath = args[1]
			}
			cm, raw, err := downloadConfig(args[0], dirPath, filter)
			if err != nil {
				return err
			}

			if len(cm.Repos) == 0 {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "No repositories selected for initialization.")
				return err
			}

			g, err := dm.GetGit()
			if err != nil {
				return err
			}
			if err := publishConfig(cm.ConfigPath, raw); err != nil {
				return err
			}

			initFn := func(cloneOps git.CloneOps) (struct{}, error) {
				return struct{}{}, g.Clone(cloneOps)
			}

			initArgs := make([]git.CloneOps, 0, len(cm.Repos))
			for _, repo := range cm.Repos {
				initArgs = append(initArgs, git.CloneOps{
					Remote: repo.GitConfig.Remote,
					Path:   repo.GitConfig.Path,
					Refs:   repo.GitConfig.Refs,
				})
			}

			results := runner.Run(initFn, initArgs)

			var failures []error
			for i, res := range results {
				logger := log.NewRepoLogger(os.Stdout, cm.Repos[i].Name)
				if res.Error != nil {
					logger.Error("%s", res.Error)
					failures = append(failures, fmt.Errorf("%s: %w", cm.Repos[i].Name, res.Error))
				} else {
					logger.Success("successfully cloned")
				}
			}

			if len(failures) > 0 {
				if filter.HasIncludes() || cmd.Flags().Changed("exclude") {
					return fmt.Errorf("%w\nConfiguration retained at %s; after fixing the errors, run glock init local from its directory with the same source filters", errors.Join(failures...), cm.ConfigPath)
				}
				return fmt.Errorf("%w\nConfiguration retained at %s; after fixing the errors, set GLOCK_CONFIG_PATH to that file and run glock init local", errors.Join(failures...), cm.ConfigPath)
			}
			return nil
		},
	}
	filter = sourceflags.Bind(cmd)
	return cmd
}
