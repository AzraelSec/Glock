package orchestrator

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/runtime"
)

func TestWaitExitContextCollectsCompletedFailuresAfterLiveLaunch(t *testing.T) {
	failure := errors.New("component failed")
	cleanup := errors.New("cleanup failed")
	finished := &componentStart{done: make(chan struct{}), result: errors.Join(failure, cleanup)}
	close(finished.done)
	starts := ComponentStarts{{done: make(chan struct{})}, finished}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err, completed := starts.WaitExitContext(ctx)
	if completed || !errors.Is(err, failure) || !errors.Is(err, cleanup) {
		t.Fatalf("got (%v, %v), want both completed errors and completed=false", err, completed)
	}
}

func startupConfig(t *testing.T, dir, body string) *Orchestrator {
	t.Helper()
	cfg, err := config.ParseConfig([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	o := NewOrchestratorWithOptions(cfg, dir, Options{StopTimeout: 100 * time.Millisecond})
	t.Cleanup(func() { _ = o.Close() })
	return o
}

func TestStartupSharesPrerequisiteAndFallsBackToLaunch(t *testing.T) {
	dir := t.TempDir()
	o := startupConfig(t, dir, `
tasks:
  start-db: {run: 'echo db >> started'}
  before-app: {run: 'test -f db-available && touch app-hook'}
components:
  db:
    run: sleep 60
    on: {startup: [start-db]}
    readiness: {exec: 'test -f db-available', interval: 10ms}
  cache:
    run: sleep 60
  app:
    run: sleep 60
    depends_on: [db, cache]
    on: {startup: [before-app]}
  worker:
    run: sleep 60
    depends_on: [db, cache]
workspaces:
  local: [app, worker]
`)
	result := make(chan error, 1)
	go func() { result <- o.StartWorkspace("local") }()
	waitLifecycle(t, func() bool {
		for _, c := range o.Components(runtime.WorkspaceAll) {
			if c.Component.Name == "db" {
				return c.Startup.State == runtime.StartupChecking
			}
		}
		return false
	})
	if _, err := os.Stat(filepath.Join(dir, "app-hook")); !os.IsNotExist(err) {
		t.Fatalf("dependent hook ran before readiness: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "db-available"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := receiveAction(t, result); err != nil {
		t.Fatal(err)
	}
	if got := readMarker(t, dir, "started"); got != "db\n" {
		t.Fatalf("prerequisite started more than once: %q", got)
	}
	for _, c := range o.Components(runtime.WorkspaceAll) {
		want := runtime.StartupUnchecked
		if c.Component.Name == "db" {
			want = runtime.StartupReady
		}
		if c.Startup.State != want || !o.procMgr.IsRunning(c.Component.Name) {
			t.Fatalf("%s: %+v", c.Component.Name, c.Startup)
		}
	}
	if err := o.StopComponent("cache"); err == nil || !strings.Contains(err.Error(), "depends on it") {
		t.Fatalf("stopped a live prerequisite: %v", err)
	}
}

func TestReadinessTimeoutBlocksOnlyWaitingDependents(t *testing.T) {
	dir := t.TempDir()
	o := startupConfig(t, dir, `
tasks:
  cleanup: {run: 'echo cleaned >> cleanup-log'}
components:
  db:
    run: sleep 60
    readiness: {exec: 'exit 8', timeout: 500ms, interval: 1s}
    on: {shutdown: [cleanup]}
  gated:
    run: 'touch incorrectly-started; sleep 60'
    depends_on: [db]
  ungated:
    run: sleep 60
    depends_on: {db: {condition: started}}
workspaces:
  local: [gated, ungated]
`)
	err := o.StartWorkspace("local")
	for _, want := range []string{"readiness timed out", "code 8", "gated: blocked by component db"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q in %v", want, err)
		}
	}
	if !o.procMgr.IsRunning("ungated") || o.procMgr.IsRunning("db") {
		t.Fatal("launch-only consumer should outlive a failed prerequisite check")
	}
	if _, err := os.Stat(filepath.Join(dir, "incorrectly-started")); !os.IsNotExist(err) {
		t.Fatalf("blocked service ran: %v", err)
	}
	if err := o.Stop(); err != nil {
		t.Fatal(err)
	}
	if got := readMarker(t, dir, "cleanup-log"); got != "cleaned\n" {
		t.Fatalf("cleanup did not run exactly once: %q", got)
	}
}

func TestShutdownCancelsProbeAndCleansUpInDependencyOrder(t *testing.T) {
	dir := t.TempDir()
	o := startupConfig(t, dir, `
tasks:
  app-down: {run: 'echo app >> cleanup-log'}
  db-down: {run: 'echo db >> cleanup-log'}
components:
  db:
    run: sleep 60
    readiness: {exec: 'touch probing; sleep 60', attempt_timeout: 30s}
    on: {shutdown: [db-down]}
  app:
    run: sleep 60
    depends_on: {db: {condition: started}}
    on: {shutdown: [app-down]}
`)
	result := make(chan error, 1)
	go func() { result <- o.StartComponent("app") }()
	waitLifecycle(t, func() bool {
		_, err := os.Stat(filepath.Join(dir, "probing"))
		return err == nil && o.procMgr.IsRunning("app")
	})
	if err := o.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := receiveAction(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("probe was not canceled: %v", err)
	}
	if got := readMarker(t, dir, "cleanup-log"); got != "app\ndb\n" {
		t.Fatalf("cleanup order: %q", got)
	}
}

func TestReadinessHTTPAndTCP(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
		t.Skipf("loopback sockets are unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	server := &httptest.Server{Listener: listener, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/ready", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})}}
	server.Start()
	t.Cleanup(server.Close)

	o := NewOrchestrator(&config.Config{}, t.TempDir())
	t.Cleanup(func() { _ = o.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for _, r := range []config.Readiness{{HTTP: server.URL + "/ready"}, {TCP: listener.Addr().String()}} {
		if err := o.probe(ctx, "", r); err != nil {
			t.Fatal(err)
		}
	}
	if err := o.probe(ctx, "", config.Readiness{HTTP: server.URL + "/redirect"}); err == nil || !strings.Contains(err.Error(), "302") {
		t.Fatalf("redirect counted as ready: %v", err)
	}
}

func TestRestartRechecksReadinessForNewDependents(t *testing.T) {
	dir := t.TempDir()
	o := startupConfig(t, dir, `
tasks:
  clear: {run: 'rm -f ready'}
components:
  api:
    run: sleep 60
    readiness: {exec: 'test -f ready', interval: 10ms}
    on: {shutdown: [clear]}
  existing:
    run: sleep 60
    depends_on: [api]
  new:
    run: sleep 60
    depends_on: {api: {condition: ready}}
`)
	marker := filepath.Join(dir, "ready")
	markReady := func() {
		t.Helper()
		if err := os.WriteFile(marker, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	markReady()
	if err := o.StartComponent("existing"); err != nil {
		t.Fatal(err)
	}
	restarted := make(chan error, 1)
	go func() { restarted <- o.RestartComponent("api") }()
	waitLifecycle(t, func() bool {
		for _, c := range o.Components(runtime.WorkspaceAll) {
			if c.Component.Name == "api" {
				return c.Startup.State == runtime.StartupChecking
			}
		}
		return false
	})
	dependent := make(chan error, 1)
	go func() { dependent <- o.StartComponent("new") }()
	waitLifecycle(t, func() bool {
		for _, c := range o.Components(runtime.WorkspaceAll) {
			if c.Component.Name == "new" {
				return c.Startup.State == runtime.StartupWaiting
			}
		}
		return false
	})
	if !o.procMgr.IsRunning("existing") || o.procMgr.IsRunning("new") {
		t.Fatal("restart changed the wrong dependent lifecycle")
	}
	markReady()
	for _, result := range []chan error{restarted, dependent} {
		if err := receiveAction(t, result); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCleanExitBeforeReadinessBlocksDependent(t *testing.T) {
	o := startupConfig(t, t.TempDir(), `
components:
  api:
    run: exit 0
    readiness: {exec: 'sleep 60', attempt_timeout: 30s}
  client:
    run: sleep 60
    depends_on: [api]
`)
	err := o.StartComponent("client")
	for _, want := range []string{"process exited (Stopped) before readiness passed", "client: blocked by component api"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q in %v", want, err)
		}
	}
}
