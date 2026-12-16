package sourceflags

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/AzraelSec/glock/internal/config"
	"github.com/spf13/cobra"
)

func TestSourceSelection(t *testing.T) {
	project := &config.Project{Config: &config.Config{Sources: map[string]config.Source{
		"api":    {Type: config.SourceTypeGitHub},
		"web":    {Type: config.SourceTypeGitHub},
		"worker": {Type: config.SourceTypeGitHub},
		"tools":  {Type: config.SourceTypeFilesystem},
	}}}
	for _, tc := range []struct {
		name       string
		args, want []string
		diagnostic string
	}{
		{name: "default", want: []string{"api", "web", "worker"}},
		{name: "repeated and comma-separated", args: []string{"--sources", "web,api", "--sources", "api,worker", "--exclude", "web,tools", "--exclude", "worker"}, want: []string{"api"}},
		{name: "explicit empty", args: []string{"--sources="}},
		{name: "all excluded", args: []string{"--sources", "api", "--exclude", "api"}},
		{name: "known ineligible excluded", args: []string{"--exclude", "tools"}, want: []string{"api", "web", "worker"}},
		{name: "unknown inclusion", args: []string{"--sources", "missing"}, diagnostic: `unknown source "missing" in --sources`},
		{name: "unknown exclusion", args: []string{"--exclude", "missing"}, diagnostic: `unknown source "missing" in --exclude`},
		{name: "ineligible inclusion", args: []string{"--sources", "tools", "--exclude", "tools"}, diagnostic: `source "tools" in --sources is not eligible for status: requires a github source`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := &cobra.Command{Use: "status"}
			filter := Bind(cmd)
			if err := cmd.ParseFlags(tc.args); err != nil {
				t.Fatal(err)
			}
			selected, err := filter.Select(project, GitOnly)
			if tc.diagnostic != "" {
				if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
					t.Fatalf("want %q, got %v", tc.diagnostic, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if names := slices.Sorted(maps.Keys(selected.Config.Sources)); !slices.Equal(names, tc.want) {
				t.Fatalf("selected %v, want %v", names, tc.want)
			}
			if len(project.Config.Sources) != 4 {
				t.Fatal("filter modified the full project")
			}
		})
	}
}
