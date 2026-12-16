package init_cmd

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AzraelSec/glock/cmd/cli/commands/sourceflags"
	"github.com/spf13/cobra"

	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/dependency"
)

type configTransport struct {
	status int
	raw    string
}

func (r configTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: r.status, Status: http.StatusText(r.status), Body: io.NopCloser(strings.NewReader(r.raw)), Header: make(http.Header)}, nil
}

func TestRemoteConfigValidationAndPublication(t *testing.T) {
	filter := sourceflags.Bind(&cobra.Command{Use: "remote"})
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	const sources = "sources: {x: {type: github, url: 'git@github.com:org/repo.git', head: main, path: repo}}\n"
	for _, tc := range []configTransport{
		{404, "not found"},
		{200, "components: {x: {run: echo}}"},
		{200, "sources: {x: {type: github}}"},
	} {
		http.DefaultTransport = tc
		dir := filepath.Join(t.TempDir(), "project")
		if _, _, err := downloadConfig("https://example.invalid/config", dir, filter); err == nil {
			t.Fatal("invalid remote config accepted")
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatal("invalid config created destination")
		}
	}
	http.DefaultTransport = configTransport{200, sources}
	dir := filepath.Join(t.TempDir(), "project")
	cm, raw, err := downloadConfig("https://example.invalid/config", dir, filter)
	if err != nil {
		t.Fatal(err)
	}
	path := cm.ConfigPath
	if err := publishConfig(path, raw); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	if err := publishConfig(path, []byte("different")); err == nil {
		t.Fatal("overwrote config")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("existing file changed")
	}
}

func TestRemoteInitRejectsMissingYAMLDocument(t *testing.T) {
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	for _, tc := range []struct{ name, raw string }{
		{"blank", ""},
		{"whitespace only", " \n  \n"},
		{"comment only", "# Project configuration\n  # Add sources here\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			http.DefaultTransport = configTransport{http.StatusOK, tc.raw}
			target := filepath.Join(t.TempDir(), "project")
			cmd := remoteCommand(dependency.NewManager())
			cmd.SetArgs([]string{"https://example.invalid/glock.yml", target})
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "no YAML document found") {
				t.Fatalf("expected missing YAML document error, got %v", err)
			}
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatalf("expected the destination to remain absent, got %v", err)
			}
		})
	}
}

func TestInitReportsCloneFailure(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "repo"), 0700); err != nil {
		t.Fatal(err)
	}
	raw := "sources: {x: {type: github, url: 'git@github.com:org/repo.git', head: main, path: repo}}\n"
	path := filepath.Join(root, "glock.yml")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.ConfigPathEnv, path)
	cmd := localCommand(dependency.NewManager())
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "not a usable Git checkout") {
		t.Fatalf("expected clone failure, got %v", err)
	}
}

func TestRemoteSelectionPrecedesPublication(t *testing.T) {
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	const raw = `sources:
  api: {type: github, url: 'https://example.com/org/api.git', head: main, path: api}
  web: {type: github, url: 'https://example.com/org/web.git', head: main, path: web}
  assets: {type: filesystem, path: public}
`
	http.DefaultTransport = configTransport{http.StatusOK, raw}
	for _, tc := range []struct {
		name      string
		flags     []string
		wantError string
	}{
		{"unknown", []string{"--exclude", "typo"}, `unknown source "typo"`},
		{"ineligible", []string{"--sources", "assets"}, "requires a github source"},
		{"empty", []string{"--sources", "api", "--exclude", "api,assets"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "project")
			cmd := remoteCommand(dependency.NewManager())
			cmd.SetArgs(append([]string{"https://example.invalid/config", target}, tc.flags...))
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			err := cmd.Execute()
			if tc.wantError == "" && err != nil || tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError)) {
				t.Fatalf("expected %q, got %v", tc.wantError, err)
			}
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatalf("selection created the destination: %v", err)
			}
		})
	}

	cmd := &cobra.Command{Use: "remote"}
	filter := sourceflags.Bind(cmd)
	if err := cmd.ParseFlags([]string{"--sources", "api,web", "--exclude", "web,assets"}); err != nil {
		t.Fatal(err)
	}
	cm, downloaded, err := downloadConfig("https://example.invalid/config", t.TempDir(), filter)
	if err != nil {
		t.Fatal(err)
	}
	if len(cm.Repos) != 1 || cm.Repos[0].Name != "api" {
		t.Fatalf("wrong clone targets: %+v", cm.Repos)
	}
	if err := publishConfig(cm.ConfigPath, downloaded); err != nil {
		t.Fatal(err)
	}
	if contents, err := os.ReadFile(cm.ConfigPath); err != nil || string(contents) != raw {
		t.Fatalf("published file differs from the downloaded config: %v", err)
	}
}
