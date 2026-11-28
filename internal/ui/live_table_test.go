package ui

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
)

func TestLiveTableFitsAndKeepsFinalResults(t *testing.T) {
	table := liveTable{
		rows: []LiveRow{
			{Source: "api", Target: "main"},
			{Source: "site", Target: "release"},
			{Source: "site-docs", Target: "main"},
			{Source: "tools", Target: "main"},
			{Source: "whoami", Target: "v1.11.0"},
		},
		statuses: []liveStatus{
			{phase: LivePulling},
			{phase: LiveFailed, detail: "Git error\nsecond line"},
			{phase: LiveWaiting, detail: "Waiting for site"},
			{phase: LiveSkipped, detail: "Working tree has changes"},
			{phase: LiveReset, detail: "Detached at tag"},
		},
		renderer: lipgloss.NewRenderer(io.Discard),
	}
	wide := table.view(100, 12, 8*time.Second, false)
	for _, want := range []string{"3 of 5 finished", "Pulling", "Git error second line", "Waiting for site", "Detached at tag"} {
		if !strings.Contains(wide, want) {
			t.Errorf("missing %q:\n%s", want, wide)
		}
	}
	narrow := table.view(40, 7, 8*time.Second, false)
	if width, height := lipgloss.Size(narrow); width >= 40 || height >= 7 || !strings.Contains(narrow, "more sources") {
		t.Errorf("narrow view is %dx%d:\n%s", width, height, narrow)
	}
	final := table.view(40, 7, 8*time.Second, true)
	for _, want := range []string{"2 not run", "site-docs", "whoami"} {
		if !strings.Contains(final, want) {
			t.Errorf("missing %q in final view:\n%s", want, final)
		}
	}
}
