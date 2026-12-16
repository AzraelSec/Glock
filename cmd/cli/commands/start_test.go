package commands

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AzraelSec/glock/internal/config"
)

func TestStartSelection(t *testing.T) {
	cfg := &config.Config{
		Components: map[string]config.Component{"api": {}, "web": {}, "worker": {}},
		Workspaces: map[string][]string{
			"backend":  {"worker", "api"},
			"frontend": {"web", "api"},
			"empty":    nil,
		},
	}
	for _, tc := range []struct {
		name                         string
		components, workspaces, want []string
	}{
		{name: "default", want: []string{"api", "web", "worker"}},
		{name: "component", components: []string{"web"}, want: []string{"web"}},
		{name: "multiple components", components: []string{"web", "api", "web"}, want: []string{"api", "web"}},
		{name: "workspace", workspaces: []string{"backend"}, want: []string{"api", "worker"}},
		{name: "multiple workspaces", workspaces: []string{"frontend", "backend", "frontend"}, want: []string{"api", "web", "worker"}},
		{name: "empty workspace", workspaces: []string{"empty"}},
		{name: "components override workspaces", components: []string{"web"}, workspaces: []string{"backend", "unknown"}, want: []string{"web"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			names, err := selectedComponents(cfg, tc.components, tc.workspaces)
			if err != nil || !slices.Equal(names, tc.want) {
				t.Fatalf("got %v, %v; want %v", names, err, tc.want)
			}
		})
	}
}

func TestStartStreamsHooksAndAllLines(t *testing.T) {
	cfg, err := config.ParseConfig([]byte(`components:
  api:
    run: 'i=0; while [ "$i" -lt 24 ]; do echo "line-$i"; i=$((i+1)); done; echo error >&2'
    on: {startup: [setup], shutdown: [cleanup]}
tasks:
  setup: {run: echo setup}
  cleanup: {run: echo cleanup}
  app: {run: echo application}
on: {startup: [app]}
`))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	if err = runStart(ctx, &config.Project{Config: cfg, Root: t.TempDir()}, []string{"api"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}

	// Cleanup can begin after the process exits, while its stdout still
	// drains. Check each stream's order independently.
	var componentLines, hookLines []string
	for line := range strings.SplitSeq(strings.TrimSpace(stdout.String()), "\n") {
		if strings.HasPrefix(line, "[api] ") {
			componentLines = append(componentLines, line)
		} else {
			hookLines = append(hookLines, line)
		}
	}
	if len(componentLines) != 24 {
		t.Fatalf("want 24 component lines, got %d: %q", len(componentLines), componentLines)
	}
	for i, line := range componentLines {
		if line != fmt.Sprintf("[api] line-%d", i) {
			t.Fatalf("line %d: %q", i, line)
		}
	}
	wantHooks := []string{"[app] application", "[api/setup] setup", "[api/cleanup] cleanup"}
	if !slices.Equal(hookLines, wantHooks) {
		t.Fatalf("hooks: got %q, want %q", hookLines, wantHooks)
	}
	if stderr.String() != "[api] error\n" {
		t.Fatalf("stderr: %q", stderr.String())
	}
}

func TestStartFailureAndCleanup(t *testing.T) {
	for _, run := range []string{"exit 4", "echo done"} {
		t.Run(run, func(t *testing.T) {
			root := t.TempDir()
			cfg := &config.Config{Components: map[string]config.Component{"api": {Run: run, On: &config.On{Shutdown: []string{"cleanup"}}}}, Tasks: map[string]config.Task{"cleanup": {Run: "touch cleaned"}}}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var stdout, stderr bytes.Buffer
			err := runStart(ctx, &config.Project{Config: cfg, Root: root}, []string{"api"}, &stdout, &stderr)
			if (err != nil) != (run == "exit 4") {
				t.Fatalf("run %s error: %v", run, err)
			}
			if _, err = os.Stat(filepath.Join(root, "cleaned")); err != nil {
				t.Fatal("cleanup missing", err)
			}
		})
	}
}

func TestStartCancellationDuringInitialization(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Tasks: map[string]config.Task{"setup": {Run: "trap 'exit 130' INT; touch entered; while :; do sleep 0.01; done"}, "cleanup": {Run: "touch cleaned"}}, On: &config.On{Startup: []string{"setup"}, Shutdown: []string{"cleanup"}}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	var stdout, stderr bytes.Buffer
	go func() { done <- runStart(ctx, &config.Project{Config: cfg, Root: root}, nil, &stdout, &stderr) }()
	deadline := time.After(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(root, "entered")); err == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("setup did not start")
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown blocked")
	}
	if _, err := os.Stat(filepath.Join(root, "cleaned")); err != nil {
		t.Fatal("cleanup missing", err)
	}
}

func TestStartPropagatesShutdownError(t *testing.T) {
	cfg := &config.Config{Components: map[string]config.Component{"api": {Run: "true", On: &config.On{Shutdown: []string{"fail"}}}}, Tasks: map[string]config.Task{"fail": {Run: "exit 7"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	if err := runStart(ctx, &config.Project{Config: cfg, Root: t.TempDir()}, []string{"api"}, &stdout, &stderr); err == nil {
		t.Fatal("cleanup failure discarded")
	}
}

func TestStartFilesystemSourceRunsInExistingDirectory(t *testing.T) {
	projectRoot := t.TempDir()
	external := t.TempDir()
	sourceName := "local"
	cfg := &config.Config{Sources: map[string]config.Source{sourceName: {Type: config.SourceTypeFilesystem, Path: &external}}, Components: map[string]config.Component{"tool": {Source: &sourceName, Run: "touch component-ran", On: &config.On{Startup: []string{"setup"}, Shutdown: []string{"cleanup"}}}}, Tasks: map[string]config.Task{"setup": {Run: "touch setup-ran"}, "cleanup": {Run: "touch cleanup-ran"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	if err := runStart(ctx, &config.Project{Config: cfg, Root: projectRoot}, []string{"tool"}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"component-ran", "setup-ran", "cleanup-ran"} {
		if _, err := os.Stat(filepath.Join(external, name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(projectRoot, name)); !os.IsNotExist(err) {
			t.Fatalf("%s unexpectedly in project root", name)
		}
	}
}

func TestStartKeepsHealthyComponentsRunning(t *testing.T) {
	for _, failure := range []string{"process", "startup hook"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			failCommand := "while [ ! -f good-started ]; do sleep .01; done; exit 7"
			bad := config.Component{Run: failCommand, On: &config.On{Shutdown: []string{"cleanup"}}}
			if failure == "startup hook" {
				bad.Run = "touch bad-launched"
				bad.On.Startup = []string{"fail"}
			}
			cfg := &config.Config{
				Components: map[string]config.Component{
					"bad":  bad,
					"good": {Run: "trap 'exit 0' INT; touch good-started; while [ ! -f bad-cleaned ]; do sleep .01; done; touch good-continued; while :; do sleep .02; done"},
				},
				Tasks: map[string]config.Task{
					"cleanup": {Run: "touch bad-cleaned"},
					"fail":    {Run: failCommand},
				},
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- runStart(ctx, &config.Project{Config: cfg, Root: dir}, []string{"bad", "good"}, io.Discard, io.Discard)
			}()
			ticker := time.NewTicker(10 * time.Millisecond)
			defer ticker.Stop()
			for {
				if _, err := os.Stat(filepath.Join(dir, "good-continued")); err == nil {
					break
				}
				select {
				case err := <-done:
					t.Fatalf("stack exited before the healthy component continued: %v", err)
				case <-ctx.Done():
					t.Fatal("healthy component did not continue after failure cleanup")
				case <-ticker.C:
				}
			}
			cancel()
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), "component bad") {
					t.Fatalf("missing failure: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("stack did not exit after cancellation")
			}
			if _, err := os.Stat(filepath.Join(dir, "bad-launched")); !os.IsNotExist(err) {
				t.Fatalf("component launched after its startup hook failed: %v", err)
			}
		})
	}
}

func TestStartHandlesLongOutputLine(t *testing.T) {
	cfg := &config.Config{Components: map[string]config.Component{"long": {Run: "head -c 2097152 /dev/zero | tr '\\0' x; echo"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	if err := runStart(ctx, &config.Project{Config: cfg, Root: t.TempDir()}, []string{"long"}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	expected := "[long] " + strings.Repeat("x", 2097152) + "\n"
	if out.String() != expected {
		t.Fatalf("output differs: %d bytes, stderr %q", out.Len(), errOut.String())
	}
}

type blockingTestWriter struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (w *blockingTestWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.entered) })
	<-w.release
	return len(p), nil
}
func TestBlockedOutputDoesNotBlockShutdown(t *testing.T) {
	writer := &blockingTestWriter{entered: make(chan struct{}), release: make(chan struct{})}
	defer close(writer.release)
	cfg := &config.Config{Components: map[string]config.Component{"one": {Run: "echo hello"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runStart(ctx, &config.Project{Config: cfg, Root: t.TempDir()}, []string{"one"}, writer, io.Discard)
	}()
	select {
	case <-writer.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("output not attempted")
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "output incomplete") {
			t.Fatalf("missing output error: %v", err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("shutdown blocked on writer")
	}
}

func TestStartPreservesFinalOutputWithoutNewline(t *testing.T) {
	cfg := &config.Config{Components: map[string]config.Component{"one": {Run: "printf no-newline"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out, stderr bytes.Buffer
	if err := runStart(ctx, &config.Project{Config: cfg, Root: t.TempDir()}, []string{"one"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "[one] no-newline" {
		t.Fatalf("unexpected output %q", got)
	}
}

func TestStartIncludesTransitiveDependenciesAcrossSources(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"backend", "frontend"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := config.ParseConfig([]byte(`
sources:
  backend: {type: github, path: backend, url: 'https://example.com/backend.git', head: main}
  frontend: {type: github, path: frontend, url: 'https://example.com/frontend.git', head: main}
tasks:
  prepare: {run: 'touch prepared'}
components:
  cache:
    run: 'while [ ! -f finished ]; do sleep .01; done'
    on: {startup: [prepare]}
  api:
    source: backend
    run: 'while [ ! -f ../finished ]; do sleep .01; done'
    depends_on: [cache]
  web:
    source: frontend
    run: 'test -f ../prepared && touch ../finished'
    depends_on: [api]
`))
	if err != nil {
		t.Fatal(err)
	}
	names, err := selectedComponents(cfg, []string{"web"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	if err := runStart(ctx, &config.Project{Config: cfg, Root: root}, names, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "finished")); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"including dependencies: cache, api", "cache: started (no readiness check)", "stack startup complete"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("wanted %q in stderr, got %q", want, stderr.String())
		}
	}
}
