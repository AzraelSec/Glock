package commands

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AzraelSec/glock/cmd/cli/commands/init_cmd"
	"github.com/AzraelSec/glock/cmd/cli/commands/status"
	switchcmd "github.com/AzraelSec/glock/cmd/cli/commands/switch_cmd"
	"github.com/AzraelSec/glock/cmd/cli/commands/tag"
	"github.com/AzraelSec/glock/cmd/cli/commands/update"
	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/dependency"
	"github.com/spf13/cobra"
)

func TestGitCommandsRejectInapplicableConfiguration(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"invalid source", "sources: {repo: {type: github, url: 'git@github.com:org/repo.git', head: main}}\n", "config.sources.repo.path"},
		{"non-git", "components: {local: {run: echo hello}}\n", "no Git sources"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "glock.yml")
			if err := os.WriteFile(path, []byte(tc.raw), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv(config.ConfigPathEnv, path)
			dm := dependency.NewManager()
			commands := []*cobra.Command{init_cmd.New(dm).Command(), status.NewStatus(dm).Command(), switchcmd.New(dm).Command(), resetFactory(dm), tag.New(dm).Command()}
			if tc.name == "invalid source" {
				commands = append(commands, update.NewCommand(dm))
			}
			for _, cmd := range commands {
				t.Run(cmd.Name(), func(t *testing.T) {
					cmd.SilenceErrors = true
					cmd.SilenceUsage = true
					cmd.SetOut(io.Discard)
					cmd.SetErr(io.Discard)
					args := []string{}
					if cmd.Name() == "init" {
						args = []string{"local"}
					}
					cmd.SetArgs(args)
					if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), tc.want) {
						t.Fatalf("want %s, got %v", tc.want, err)
					}
				})
			}
			entries, _ := os.ReadDir(root)
			if len(entries) != 1 {
				t.Fatal("command caused side effects before config rejection")
			}
		})
	}
}

func TestStartValidatesConfigAndFilterBeforeHooks(t *testing.T) {
	const hooks = "on: {startup: [side-effect]}\ntasks: {side-effect: {run: touch forbidden}}\n"
	for _, tc := range []struct {
		name string
		raw  string
		args []string
		want string
	}{
		{"invalid component", "components: {local: {run: 4}}\n" + hooks, nil, "config.components.local.run"},
		{"unknown component", hooks, []string{"--components", "unknown", "--workspaces", "unknown"}, `--components: unknown component "unknown"`},
		{"unknown workspace", hooks, []string{"--workspaces", "unknown"}, `--workspaces: unknown workspace "unknown"`},
		{"removed flag", hooks, []string{"--repos", "unknown"}, "unknown flag: --repos"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "glock.yml")
			if err := os.WriteFile(path, []byte(tc.raw), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv(config.ConfigPathEnv, path)
			cmd := startFactory(dependency.NewManager())
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			cmd.SetArgs(tc.args)
			if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
			if _, err := os.Stat(filepath.Join(root, "forbidden")); !os.IsNotExist(err) {
				t.Fatal("hook ran before validation")
			}
		})
	}
}
