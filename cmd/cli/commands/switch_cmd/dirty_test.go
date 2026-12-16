package switchcmd

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/git"
	"github.com/spf13/cobra"
)

type switchFixture struct {
	git.Git
	dirty    map[string]bool
	fetched  chan string
	switched chan string
}

func (f *switchFixture) HasChanges(repo git.Repo) (bool, error) {
	return f.dirty[repo.Path], nil
}

func (f *switchFixture) Status(repo git.Repo) (git.StatusRes, error) {
	return git.StatusRes{Branch: "feature", Change: f.dirty[repo.Path]}, nil
}

func (f *switchFixture) ListBranches(repo git.Repo) ([]git.BranchName, error) {
	return []git.BranchName{"main", git.BranchName(filepath.Base(repo.Path))}, nil
}

func (f *switchFixture) Fetch(repo git.Repo) error {
	f.fetched <- repo.Path
	return nil
}

func (f *switchFixture) Switch(repo git.Repo, _ git.BranchName, _ bool) error {
	f.switched <- repo.Path
	return nil
}

func TestPickerSkipsDirtyBranchesAndRechecksReview(t *testing.T) {
	dirty, laterDirty, clean := t.TempDir(), t.TempDir(), t.TempDir()
	fixture := &switchFixture{
		dirty:    map[string]bool{dirty: true},
		fetched:  make(chan string, 3),
		switched: make(chan string, 3),
	}
	sg := &switchGit{Git: fixture, skipDirty: true, repos: []config.LiveRepo{
		{Name: "dirty", GitConfig: git.Repo{Path: dirty}},
		{Name: "later-dirty", GitConfig: git.Repo{Path: laterDirty}},
		{Name: "clean", GitConfig: git.Repo{Path: clean}},
	}}
	if branches := sg.collectBranches(); slices.Contains(branches.names, filepath.Base(dirty)) || !slices.Contains(branches.names, "main") {
		t.Fatalf("unexpected picker branches: %+v", branches)
	}
	plan := sg.branchImpact("main", false)
	if plan[0].kind != dirtySkipped || plan[1].kind != eligible {
		t.Fatalf("unexpected review: %+v", plan)
	}

	fixture.dirty[laterDirty] = true
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.SetOut(&out)
	if err := sg.runSwitch(cmd, nil, "main", false, plan); err != nil {
		t.Fatal(err)
	}
	close(fixture.fetched)
	close(fixture.switched)
	for _, calls := range []chan string{fixture.fetched, fixture.switched} {
		var paths []string
		for path := range calls {
			paths = append(paths, path)
		}
		if !slices.Equal(paths, []string{clean}) {
			t.Errorf("expected only clean checkout to be touched, got %v", paths)
		}
	}
	if strings.Count(out.String(), "Skipped") != 2 {
		t.Errorf("expected both dirty rows to be skipped: %s", &out)
	}
}
