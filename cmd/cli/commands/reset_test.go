package commands

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/dependency"
	"github.com/AzraelSec/glock/internal/git"
	"github.com/AzraelSec/glock/internal/ui"
)

func runResetGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	options := []string{
		"-C", dir,
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "user.name=Test",
		"-c", "user.email=test@example.com",
		"-c", "commit.gpgSign=false",
		"-c", "tag.gpgSign=false",
	}
	out, err := exec.Command("git", append(options, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func resetCheckout(t *testing.T, root, name string) string {
	t.Helper()
	repo := filepath.Join(root, name)
	runResetGit(t, root, "init", "-q", "-b", "main", repo)
	runResetGit(t, repo, "commit", "--allow-empty", "-qm", "initial")
	return repo
}

func setResetConfig(t *testing.T, root, sources string) {
	t.Helper()
	path := filepath.Join(root, "glock.yml")
	if err := os.WriteFile(path, []byte("sources:\n"+sources), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.ConfigPathEnv, path)
}

func runReset(t *testing.T, args []string) {
	t.Helper()
	cmd := resetFactory(dependency.NewManager())
	cmd.SetArgs(args)
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
}

func TestResetChecksOutTagWithoutPull(t *testing.T) {
	root := t.TempDir()
	repo := resetCheckout(t, root, "repo")
	taggedCommit := runResetGit(t, repo, "rev-parse", "HEAD")
	runResetGit(t, repo, "tag", "-am", "release", "release/v1.0.0")
	runResetGit(t, repo, "commit", "--allow-empty", "-qm", "after release")
	setResetConfig(t, root, `  pinned: {type: github, url: 'https://example.com/org/repo.git', head: release/v1.0.0, path: repo}
`)

	// There is no upstream. Both a branch checkout and a repeat reset must succeed.
	for _, args := range [][]string{{}, {"--skip-pull"}, {}} {
		runReset(t, args)
		if branch := runResetGit(t, repo, "branch", "--show-current"); branch != "" {
			t.Fatalf("expected detached HEAD, on branch %q", branch)
		}
		if head := runResetGit(t, repo, "rev-parse", "HEAD"); head != taggedCommit {
			t.Fatalf("expected tagged commit %s, got %s", taggedCommit, head)
		}
	}
}

func TestResetBranchPullAndSkipPull(t *testing.T) {
	root := t.TempDir()
	origin := resetCheckout(t, root, "origin")
	initial := runResetGit(t, origin, "rev-parse", "HEAD")
	runResetGit(t, origin, "tag", "main")
	repo := filepath.Join(root, "repo")
	runResetGit(t, root, "clone", "-q", "--branch", "main", origin, repo)
	runResetGit(t, origin, "commit", "--allow-empty", "-qm", "new upstream commit")
	upstream := runResetGit(t, origin, "rev-parse", "HEAD")
	setResetConfig(t, root, `  branch: {type: github, url: 'https://example.com/org/repo.git', head: main, path: repo}
`)

	for _, tc := range []struct {
		name string
		args []string
		head string
	}{
		{"skip pull", []string{"--skip-pull"}, initial},
		{"pull", []string{}, upstream},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runResetGit(t, repo, "switch", "--detach", initial)
			runReset(t, tc.args)
			if branch := runResetGit(t, repo, "branch", "--show-current"); branch != "main" {
				t.Fatalf("expected main branch to take precedence over the tag, got %q", branch)
			}
			if head := runResetGit(t, repo, "rev-parse", "HEAD"); head != tc.head {
				t.Fatalf("expected commit %s, got %s", tc.head, head)
			}
		})
	}
}

func TestResetSerializesSourcesSharingCheckout(t *testing.T) {
	root := t.TempDir()
	repo := resetCheckout(t, root, "repo")
	runResetGit(t, repo, "tag", "earlier")
	runResetGit(t, repo, "commit", "--allow-empty", "-qm", "next release")
	runResetGit(t, repo, "tag", "later")
	later := runResetGit(t, repo, "rev-parse", "HEAD")
	runResetGit(t, repo, "commit", "--allow-empty", "-qm", "after both releases")
	if err := os.Symlink(repo, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	setResetConfig(t, root, `  second: {type: github, url: 'https://example.com/org/repo.git', head: later, path: alias}
  first: {type: github, url: 'https://example.com/org/repo.git', head: earlier, path: repo}
`)
	runReset(t, []string{})
	if head := runResetGit(t, repo, "rev-parse", "HEAD"); head != later {
		t.Fatalf("expected final commit %s from source second, got %s", later, head)
	}
}

func TestResetSerializesRecursiveSubmoduleCheckout(t *testing.T) {
	root := t.TempDir()
	upstream := resetCheckout(t, root, "upstream")
	parent := resetCheckout(t, root, "parent")
	runResetGit(t, parent, "-c", "protocol.file.allow=always", "submodule", "add", "-q", upstream, "child")
	runResetGit(t, parent, "commit", "-qm", "record initial submodule commit")
	runResetGit(t, parent, "tag", "parent-release")
	parentRelease := runResetGit(t, parent, "rev-parse", "HEAD")
	child := filepath.Join(parent, "child")
	runResetGit(t, child, "commit", "--allow-empty", "-qm", "new submodule release")
	runResetGit(t, child, "tag", "child-release")
	childRelease := runResetGit(t, child, "rev-parse", "HEAD")
	runResetGit(t, parent, "add", "child")
	runResetGit(t, parent, "commit", "-qm", "record new submodule commit")
	runResetGit(t, parent, "config", "submodule.recurse", "true")
	if err := os.Symlink(child, filepath.Join(root, "child-alias")); err != nil {
		t.Fatal(err)
	}
	setResetConfig(t, root, `  submodule: {type: github, url: 'https://example.com/org/child.git', head: child-release, path: child-alias}
  parent: {type: github, url: 'https://example.com/org/parent.git', head: parent-release, path: parent}
`)

	runReset(t, []string{"--skip-pull"})
	if head := runResetGit(t, parent, "rev-parse", "HEAD"); head != parentRelease {
		t.Errorf("parent HEAD = %s, want %s", head, parentRelease)
	}
	if head := runResetGit(t, child, "rev-parse", "HEAD"); head != childRelease {
		t.Errorf("submodule HEAD = %s, want %s after its parent reset", head, childRelease)
	}
}

func TestResetRunsIndependentGitDirectoriesConcurrently(t *testing.T) {
	root := t.TempDir()
	primary := resetCheckout(t, root, "primary ")
	independent := resetCheckout(t, root, "primary sibling")
	nested := resetCheckout(t, primary, "nested")
	linked := filepath.Join(root, "linked")
	runResetGit(t, nested, "worktree", "add", "-q", "--detach", linked)
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(primary, alias); err != nil {
		t.Fatal(err)
	}
	targets := []config.LiveRepo{
		{Name: "first", GitConfig: git.Repo{Path: primary, Refs: "first"}},
		{Name: "independent", GitConfig: git.Repo{Path: independent, Refs: "independent"}},
		{Name: "second", GitConfig: git.Repo{Path: alias, Refs: "second"}},
		{Name: "third", GitConfig: git.Repo{Path: linked, Refs: "third"}},
		{Name: "z-nested", GitConfig: git.Repo{Path: nested, Refs: "z-nested"}},
	}
	g, err := git.NewGitCLI()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	firstStarted, independentStarted := make(chan struct{}), make(chan struct{})
	firstFinished, secondFinished := make(chan struct{}), make(chan struct{})
	thirdFinished := make(chan struct{})

	var invocations sync.Map
	results := resetRepositories(g, targets, func(int, ui.LivePhase, string) {}, func(repo git.Repo, _ func(ui.LivePhase, string)) (bool, error) {
		if _, seen := invocations.LoadOrStore(repo.Refs, true); seen {
			return false, errors.New("reset callback ran twice")
		}
		switch repo.Refs {
		case "first":
			close(firstStarted)
			select {
			case <-independentStarted:
				close(firstFinished)
			case <-ctx.Done():
				return false, errors.New("independent checkout did not start during first reset")
			}
		case "independent":
			close(independentStarted)
			select {
			case <-firstStarted:
			case <-ctx.Done():
				return false, errors.New("first checkout did not start during independent reset")
			}
		case "second":
			select {
			case <-firstFinished:
				close(secondFinished)
			default:
				return false, errors.New("symlink alias ran before first reset finished")
			}
		case "third":
			select {
			case <-secondFinished:
				close(thirdFinished)
			default:
				return false, errors.New("linked worktree ran before second reset finished")
			}
		case "z-nested":
			select {
			case <-thirdFinished:
			default:
				return false, errors.New("nested checkout ran before linked worktree reset finished")
			}
		}
		return false, nil
	})
	for _, target := range targets {
		if _, ok := invocations.Load(target.GitConfig.Refs); !ok {
			t.Errorf("%s: reset callback did not run", target.Name)
		}
	}
	for i, result := range results {
		if result.err != nil {
			t.Errorf("%s: %v", targets[i].Name, result.err)
		}
	}
}

func TestResetExcludesSourcesBeforeCheckingWorkingTrees(t *testing.T) {
	root := t.TempDir()
	dirty := resetCheckout(t, root, "local-dirty")
	omitted := resetCheckout(t, root, "local-omitted")
	clean := resetCheckout(t, root, "local-clean")
	for _, repo := range []string{dirty, omitted, clean} {
		runResetGit(t, repo, "switch", "-qc", "feature")
	}
	if err := os.WriteFile(filepath.Join(dirty, "work.txt"), []byte("in progress"), 0600); err != nil {
		t.Fatal(err)
	}
	setResetConfig(t, root, `  api: {type: github, url: 'https://example.com/org/api.git', head: main, path: local-dirty}
  docs: {type: github, url: 'https://example.com/org/docs.git', head: main, path: local-omitted}
  web: {type: github, url: 'https://example.com/org/web.git', head: main, path: local-clean}
`)

	for _, tc := range []struct {
		args    []string
		wantErr string
	}{
		{[]string{"--skip-pull"}, "not clean"},
		{[]string{"--skip-pull", "--exclude", "api,typo"}, `unknown source "typo" in --exclude`},
	} {
		cmd := resetFactory(dependency.NewManager())
		cmd.SetArgs(tc.args)
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("reset %v: expected %q, got %v", tc.args, tc.wantErr, err)
		}
	}

	runReset(t, []string{"--exclude", "api,docs,web"})
	if branch := runResetGit(t, clean, "branch", "--show-current"); branch != "feature" {
		t.Fatalf("validation or excluding every source switched web to %q", branch)
	}

	runReset(t, []string{"--skip-pull", "--exclude", "api", "--exclude", "docs"})
	for _, repo := range []string{dirty, omitted} {
		if branch := runResetGit(t, repo, "branch", "--show-current"); branch != "feature" {
			t.Errorf("excluded checkout %s switched to %q", repo, branch)
		}
	}
	if branch := runResetGit(t, clean, "branch", "--show-current"); branch != "main" {
		t.Errorf("clean checkout stayed on %q", branch)
	}
}

func TestResetSkipDirtySkipsSwitchAndPull(t *testing.T) {
	root := t.TempDir()
	origin := resetCheckout(t, root, "origin")
	initial := runResetGit(t, origin, "rev-parse", "HEAD")
	for _, name := range []string{"api", "worker", "web"} {
		runResetGit(t, root, "clone", "-q", origin, name)
	}
	runResetGit(t, origin, "commit", "--allow-empty", "-qm", "upstream change")
	upstream := runResetGit(t, origin, "rev-parse", "HEAD")
	runResetGit(t, filepath.Join(root, "worker"), "switch", "-qc", "feature")
	for _, name := range []string{"api", "worker"} {
		dir := filepath.Join(root, name)
		if err := os.WriteFile(filepath.Join(dir, "work.txt"), []byte("in progress"), 0600); err != nil {
			t.Fatal(err)
		}
		runResetGit(t, dir, "add", "work.txt")
	}
	setResetConfig(t, root, `  api: {type: github, url: 'https://example.com/org/api.git', head: main, path: api}
  docs: {type: github, url: 'https://example.com/org/docs.git', head: main, path: missing-docs}
  worker: {type: github, url: 'https://example.com/org/worker.git', head: main, path: worker}
  web: {type: github, url: 'https://example.com/org/web.git', head: main, path: web}
`)

	var out bytes.Buffer
	cmd := resetFactory(dependency.NewManager())
	cmd.SetArgs([]string{"--exclude", "docs", "--skip-dirty"})
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	if head := runResetGit(t, filepath.Join(root, "api"), "rev-parse", "HEAD"); head != initial {
		t.Errorf("dirty checkout on main pulled to %s", head)
	}
	if branch := runResetGit(t, filepath.Join(root, "worker"), "branch", "--show-current"); branch != "feature" {
		t.Errorf("dirty checkout switched to %q", branch)
	}
	if head := runResetGit(t, filepath.Join(root, "web"), "rev-parse", "HEAD"); head != upstream {
		t.Errorf("clean checkout did not pull; HEAD is %s", head)
	}
	for _, name := range []string{"api", "worker"} {
		if !strings.Contains(out.String(), "["+name+"] Skipped") {
			t.Errorf("missing skip reason for %s in %q", name, out.String())
		}
		if state := runResetGit(t, filepath.Join(root, name), "status", "--porcelain"); state != "A  work.txt" {
			t.Errorf("staged change for %s was altered: %q", name, state)
		}
	}
}

func TestResetCLIReturnsNonzero(t *testing.T) {
	const child = "GLOCK_TEST_RESET_SUBPROCESS"
	if os.Getenv(child) == "1" {
		os.Args = []string{os.Args[0], "git", "reset"}
		ExecuteRoot()
		return
	}

	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "not-a-repo"), 0700); err != nil {
		t.Fatal(err)
	}
	resetCheckout(t, root, "missing-ref")
	resetCheckout(t, root, "no-upstream")
	good := resetCheckout(t, root, "good")
	runResetGit(t, good, "tag", "release")
	setResetConfig(t, root, `  missing-ref: {type: github, url: 'https://example.com/org/repo.git', head: unknown, path: missing-ref}
  no-upstream: {type: github, url: 'https://example.com/org/repo.git', head: main, path: no-upstream}
  not-a-repo: {type: github, url: 'https://example.com/org/repo.git', head: main, path: not-a-repo}
  working-tag: {type: github, url: 'https://example.com/org/repo.git', head: release, path: good}
`)

	cmd := exec.Command(os.Args[0], "-test.run=^TestResetCLIReturnsNonzero$")
	cmd.Env = append(cmd.Environ(), child+"=1")
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("expected exit status 1, got %v\n%s", err, out)
	}
	for _, want := range []string{`missing-ref: switch to "unknown"`, `no-upstream: pull branch "main"`, `not-a-repo: locate Git common directory`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("missing %q in output:\n%s", want, out)
		}
	}
	if branch := runResetGit(t, good, "branch", "--show-current"); branch != "" {
		t.Fatalf("repo with a valid tag was not reset, on branch %q", branch)
	}
}
