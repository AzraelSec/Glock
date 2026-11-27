package config

import (
	"strings"
	"testing"
	"time"
)

func TestParseStartupConfig(t *testing.T) {
	cfg, err := ParseConfigV2([]byte(`
components:
  db:
    run: postgres
    readiness: {tcp: "127.0.0.1:5432", timeout: 45s}
  api:
    run: api
    depends_on:
      db: {condition: ready}
  worker:
    run: worker
    depends_on: [api]
`))
	if err != nil {
		t.Fatal(err)
	}
	if r := cfg.Components["db"].Readiness; r.Timeout != 45*time.Second ||
		r.AttemptTimeout != time.Second || r.Interval != 500*time.Millisecond {
		t.Fatalf("unexpected readiness timing: %+v", r)
	}
	if d := cfg.Components["api"].DependsOn["db"]; d.Condition != DependencyReady {
		t.Fatalf("explicit dependency: %+v", d)
	}
	if d := cfg.Components["worker"].DependsOn["api"]; d.Condition != DependencyAuto {
		t.Fatalf("list dependency: %+v", d)
	}
}

func TestRejectInvalidStartupConfig(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"unknown", "  web: {run: web, depends_on: [missing]}\n", `unknown component "missing"`},
		{"self", "  web: {run: web, depends_on: [web]}\n", "references itself"},
		{"cycle", "  api: {run: api, depends_on: [web]}\n  web: {run: web, depends_on: [api]}\n", "api -> web -> api"},
		{"duplicate", "  web: {run: web, depends_on: [api, api]}\n  api: {run: api}\n", `duplicate dependency "api"`},
		{"strict without a check", "  web: {run: web, depends_on: {api: {condition: ready}}}\n  api: {run: api}\n", "has no readiness check"},
		{"unknown condition", "  web: {run: web, depends_on: {api: {condition: healthy}}}\n  api: {run: api}\n", "condition"},
		{"multiple checks", "  api: {run: api, readiness: {http: 'http://localhost/ready', exec: 'true'}}\n", "readiness"},
		{"no check", "  api: {run: api, readiness: {timeout: 2s}}\n", "readiness"},
		{"bad URL", "  api: {run: api, readiness: {http: /ready}}\n", "absolute HTTP or HTTPS URL"},
		{"bad HTTP port", "  api: {run: api, readiness: {http: 'http://localhost:99999/ready'}}\n", "http port"},
		{"bad TCP address", "  api: {run: api, readiness: {tcp: 'localhost:99999'}}\n", "numeric port"},
		{"blank command", "  api: {run: api, readiness: {exec: '  '}}\n", "must contain a command"},
		{"bad duration", "  api: {run: api, readiness: {exec: 'true', interval: 0s}}\n", "positive durations"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseConfigV2([]byte("components:\n" + tc.body))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("wanted %q, got %v", tc.want, err)
			}
		})
	}
}
