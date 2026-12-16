package commands

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AzraelSec/glock/cmd/cli/commands/init_cmd"
	"github.com/AzraelSec/glock/cmd/cli/commands/status"
	switchcmd "github.com/AzraelSec/glock/cmd/cli/commands/switch_cmd"
	"github.com/AzraelSec/glock/cmd/cli/commands/tag"
	"github.com/AzraelSec/glock/cmd/cli/commands/update"
	"github.com/AzraelSec/glock/internal/dependency"
	"github.com/spf13/cobra"
)

func TestCommandsSelectBeforePreflight(t *testing.T) {
	root := t.TempDir()
	setResetConfig(t, root, `  api: {type: github, url: 'https://example.com/org/api.git', head: main, path: missing}
  tools: {type: filesystem, path: tools}
`)
	dm := dependency.NewManager()
	for _, factory := range []func() *cobra.Command{
		func() *cobra.Command { return status.NewStatus(dm).Command() },
		func() *cobra.Command { return switchcmd.New(dm).Command() },
		func() *cobra.Command { return resetFactory(dm) },
		func() *cobra.Command { return tag.New(dm).Command() },
		func() *cobra.Command { return update.NewCommand(dm) },
		func() *cobra.Command { return init_cmd.New(dm).Command() },
	} {
		t.Run(factory().Name(), func(t *testing.T) {
			for _, tc := range []struct {
				args []string
				want string
			}{
				{[]string{"--exclude", "missing"}, `unknown source "missing"`},
				{[]string{"--sources", "tools"}, `source "tools" in --sources is not eligible`},
				{[]string{"--sources="}, ""},
				{[]string{"--sources", "api", "--exclude", "tools,api"}, ""},
			} {
				cmd := factory()
				cmd.SetOut(io.Discard)
				cmd.SetErr(io.Discard)
				args := tc.args
				if cmd.Name() == "init" {
					args = append([]string{"local"}, args...)
				}
				cmd.SetArgs(args)
				err := cmd.Execute()
				if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
					t.Errorf("%v: want %q, got %v", tc.args, tc.want, err)
				}
			}
		})
	}
	if _, err := os.Stat(filepath.Join(root, "missing")); !os.IsNotExist(err) {
		t.Fatal("selection created the checkout")
	}
}

func TestTagPreviewAndExecutionShareSourceSelection(t *testing.T) {
	root := t.TempDir()
	api := resetCheckout(t, root, "api")
	web := resetCheckout(t, root, "web")
	protected := resetCheckout(t, root, "protected")
	setResetConfig(t, root, `  api: {type: github, url: 'https://example.com/org/api.git', head: main, path: api}
  web: {type: github, url: 'https://example.com/org/web.git', head: main, path: web}
  protected: {type: github, url: 'https://example.com/org/protected.git', head: main, path: protected, exclude_tag: true}
tag_pattern: release
`)
	run := func(args ...string) (string, error) {
		cmd := tag.New(dependency.NewManager()).Command()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}
	if _, err := run("--sources", "protected", "--skip-push"); err == nil || !strings.Contains(err.Error(), "exclude_tag") {
		t.Fatalf("expected persistent tag policy error, got %v", err)
	}
	args := []string{"--sources", "api,web", "--sources", "api", "--exclude", "web,protected", "--pre-pull=false", "--skip-push"}
	preview, err := run(append(slices.Clone(args), "--preview")...)
	if err != nil || !strings.Contains(preview, "api") || strings.Contains(preview, "web") || strings.Contains(preview, "protected") {
		t.Fatalf("unexpected preview: %s, %v", preview, err)
	}
	if tags := runResetGit(t, api, "tag"); tags != "" {
		t.Fatalf("preview created %q", tags)
	}
	if _, err := run(append(args, "--disableTui")...); err != nil {
		t.Fatal(err)
	}
	if tags := runResetGit(t, api, "tag"); tags != "release" {
		t.Fatalf("selected source tags = %q", tags)
	}
	for _, repo := range []string{web, protected} {
		if tags := runResetGit(t, repo, "tag"); tags != "" {
			t.Errorf("excluded source %s acquired tag %q", repo, tags)
		}
	}
}
