package update

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/dependency"
	"github.com/AzraelSec/glock/internal/dir"
	"github.com/AzraelSec/glock/internal/runner"
)

func TestUpdateUsesProjectSources(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"npm", "yarn"} {
		script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' %s >> updated\nprintf 'raw updater output\\n'\n", name)
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	if _, err := exec.LookPath("git"); err == nil {
		t.Fatal("fixture unexpectedly found Git")
	}

	const gitSource = "type: github, url: 'https://example.com/org/repo.git', head: main"
	type fixture struct {
		name, definition, lockfile, want string
	}
	gitSources := []fixture{
		{"inferred", gitSource, "package-lock.json", "npm"},
		{"override", gitSource + ", updater: npm", "yarn.lock", "npm"},
		{"fallback", gitSource + ", updater: unknown", "package-lock.json", "npm"},
		{"ignore-git", gitSource + ", updater: _ignore_", "package-lock.json", ""},
	}
	filesystemSources := []fixture{
		{"relative", "type: filesystem, updater: npm", "", "npm"},
		{"absolute", "type: filesystem, updater: yarn", "", "yarn"},
		{"omitted", "type: filesystem", "package-lock.json", ""},
		{"empty", "type: filesystem, updater: ''", "package-lock.json", ""},
		{"ignore-fs", "type: filesystem, updater: _ignore_", "package-lock.json", ""},
		{"invalid", "type: filesystem, updater: unknown", "package-lock.json", ""},
		{"missing", "type: filesystem, updater: npm", "", ""},
	}
	for _, tc := range []struct {
		name    string
		sources []fixture
		args    []string
	}{
		{"git only", gitSources, []string{"--disableTui"}},
		{"filesystem only", filesystemSources, []string{"--disableTui"}},
		{"mixed default view", append(append([]fixture{}, gitSources...), filesystemSources...), []string{}},
		{"raw output", filesystemSources, []string{"--disableTui", "--output"}},
		{"excluded update errors", []fixture{filesystemSources[0], filesystemSources[5], filesystemSources[6]}, []string{"--disableTui", "--exclude", "invalid,missing"}},
		{"nothing opted in", filesystemSources[2:5], []string{"--disableTui"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := t.TempDir()
			var configText strings.Builder
			configText.WriteString("sources:\n")
			for _, source := range tc.sources {
				directory := filepath.Join(project, source.name)
				if source.name != "missing" {
					if err := os.Mkdir(directory, 0700); err != nil {
						t.Fatal(err)
					}
				}
				if source.lockfile != "" {
					if err := os.WriteFile(filepath.Join(directory, source.lockfile), nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
				path := source.name
				if source.name == "absolute" {
					path = directory
				}
				fmt.Fprintf(&configText, "  %s: {%s, path: %q}\n", source.name, source.definition, path)
			}
			path := filepath.Join(project, "glock.yml")
			if err := os.WriteFile(path, []byte(configText.String()), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv(config.ConfigPathEnv, path)
			cmd := NewCommand(dependency.NewManager())
			var stdout, stderr bytes.Buffer
			cmd.SetArgs(tc.args)
			cmd.SetIn(strings.NewReader(""))
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			report := stdout.String() + stderr.String()
			for _, source := range tc.sources {
				calls, err := os.ReadFile(filepath.Join(project, source.name, "updated"))
				if source.want == "" {
					if !os.IsNotExist(err) {
						t.Errorf("%s unexpectedly updated: %q, %v", source.name, calls, err)
					}
				} else if err != nil || string(calls) != source.want+"\n" {
					t.Errorf("%s updates: got %q, %v, want exactly one %s call", source.name, calls, err, source.want)
				}
				if tc.name == "excluded update errors" {
					continue
				}
				switch source.name {
				case "invalid":
					if !strings.Contains(report, "invalid") || !strings.Contains(report, `unsupported updater "unknown"`) {
						t.Errorf("missing invalid updater diagnostic: %s", report)
					}
				case "missing":
					if !strings.Contains(report, "missing") || !strings.Contains(report, "no such file or directory") {
						t.Errorf("missing directory diagnostic: %s", report)
					}
				}
			}
			if tc.name == "nothing opted in" && !strings.Contains(report, "No sources opted in") {
				t.Errorf("missing empty selection message: %s", report)
			}
			if tc.name == "excluded update errors" && (strings.Contains(report, "invalid") || strings.Contains(report, "missing")) {
				t.Errorf("excluded targets appeared in the update report: %s", report)
			}
			if tc.name == "raw output" && (stdout.String() != strings.Repeat("raw updater output\n", 2) || !strings.Contains(stderr.String(), "unsupported updater")) {
				t.Errorf("raw mode stdout = %q, stderr = %q", stdout.String(), stderr.String())
			}
		})
	}
}

type concurrencyUpdater struct {
	active atomic.Int32
	calls  atomic.Int32
}

func (*concurrencyUpdater) Tag() string                       { return "fixture" }
func (*concurrencyUpdater) Infer(dir.Directory) (bool, error) { return false, nil }
func (u *concurrencyUpdater) Update(_ context.Context, _ io.Writer, path string) error {
	defer u.active.Add(-1)
	if u.active.Add(1) != 1 {
		return fmt.Errorf("simultaneous update of %s", path)
	}
	u.calls.Add(1)
	time.Sleep(20 * time.Millisecond)
	return nil
}

func TestUpdateSerializesDirectoryAliases(t *testing.T) {
	root := t.TempDir()
	realPath := filepath.Join(root, "real")
	if err := os.Mkdir(realPath, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realPath, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	project := &config.Project{Root: root, Config: &config.Config{Sources: map[string]config.Source{
		"git":      {Type: config.SourceTypeGitHub, Path: new("real"), Updater: "npm"},
		"local":    {Type: config.SourceTypeFilesystem, Path: new("alias"), Updater: "npm"},
		"absolute": {Type: config.SourceTypeFilesystem, Path: &realPath, Updater: "npm"},
	}}}
	targets := updateTargets(project)
	backend := new(concurrencyUpdater)
	if len(targets) != 3 || targets[0].directory == nil {
		t.Fatalf("unexpected targets: %+v", targets)
	}
	for i := range targets {
		if targets[i].directory != targets[0].directory {
			t.Fatalf("%s did not share the directory gate", targets[i].name)
		}
		targets[i].backend = backend
	}
	for _, result := range runner.Run(func(target updateTarget) (updateResult, error) {
		return target.run(t.Context(), nil)
	}, targets) {
		if result.Error != nil {
			t.Fatal(result.Error)
		}
	}
	if calls := backend.calls.Load(); calls != 3 {
		t.Fatalf("got %d updates, want 3", calls)
	}
}
