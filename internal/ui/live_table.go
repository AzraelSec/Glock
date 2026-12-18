package ui

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/reflow/truncate"
)

type LiveRow struct {
	Source string
	Target string
}

type LivePhase int

const (
	LiveChecking LivePhase = iota
	LiveWaiting
	LiveSwitching
	LivePulling
	LiveReset
	LiveSkipped
	LiveFailed
	liveNotRun
)

type liveStatus struct {
	phase  LivePhase
	detail string
}

type liveTable struct {
	rows     []LiveRow
	statuses []liveStatus
	renderer *lipgloss.Renderer
}

func RunLiveTable(out io.Writer, rows []LiveRow, run func(func(int, LivePhase, string)) error) error {
	status := make([]liveStatus, len(rows))
	var mu sync.Mutex
	stop := make(chan struct{})
	rendered := make(chan error, 1)
	go func() {
		table := liveTable{rows: rows, statuses: make([]liveStatus, len(rows)), renderer: lipgloss.NewRenderer(out)}
		start := time.Now()
		tick := time.NewTicker(125 * time.Millisecond)
		defer tick.Stop()
		previous, previousLines := "", 0
		for {
			finished := false
			select {
			case <-stop:
				finished = true
			default:
			}
			mu.Lock()
			copy(table.statuses, status)
			mu.Unlock()
			width, height := TerminalSize(out)
			frame := table.view(width, height, time.Since(start), finished)
			if frame != "" && frame != previous {
				var clear string
				if previousLines > 0 {
					clear = fmt.Sprintf("\x1b[%dF\x1b[J", previousLines)
				}
				if _, err := io.WriteString(out, clear+frame+"\n"); err != nil {
					rendered <- err
					return
				}
				previous, previousLines = frame, strings.Count(frame, "\n")+1
			}
			if finished {
				rendered <- nil
				return
			}
			select {
			case <-tick.C:
			case <-stop:
			}
		}
	}()

	err := run(func(index int, phase LivePhase, detail string) {
		mu.Lock()
		status[index] = liveStatus{phase: phase, detail: detail}
		mu.Unlock()
	})
	close(stop)
	return errors.Join(err, <-rendered)
}

func (t liveTable) view(width, height int, elapsed time.Duration, finished bool) string {
	if width <= 1 || height <= 1 {
		return ""
	}
	var counts [liveNotRun + 1]int
	for _, status := range t.statuses {
		counts[tablePhase(status.phase, finished)]++
	}
	complete := counts[LiveReset] + counts[LiveFailed] + counts[LiveSkipped]
	var summary []string
	for _, item := range []struct {
		count int
		label string
		color lipgloss.AdaptiveColor
	}{
		{counts[LiveReset], "reset", outcomeStyles[Success].color},
		{counts[LiveFailed], "failed", outcomeStyles[Failure].color},
		{counts[LiveSkipped], "skipped", outcomeStyles[Attention].color},
		{counts[LiveChecking] + counts[LiveSwitching] + counts[LivePulling], "active", accent},
		{counts[LiveWaiting], "waiting", muted},
		{counts[liveNotRun], "not run", muted},
	} {
		if item.count > 0 {
			summary = append(summary, t.renderer.NewStyle().Foreground(item.color).Render(fmt.Sprintf("%d %s", item.count, item.label)))
		}
	}
	seconds := int(elapsed / time.Second)
	progress := fmt.Sprintf("%d of %d finished · %02d:%02d", complete, len(t.rows), seconds/60, seconds%60)
	title := Title(t.renderer).Render("Reset repositories")
	lines := []string{title}
	if gap := width - 1 - lipgloss.Width(title) - lipgloss.Width(progress); gap >= 3 {
		lines[0] += strings.Repeat(" ", gap) + progress
	} else {
		lines = append(lines, progress)
	}
	if len(summary) > 0 {
		summaryLine := summary[0]
		for _, item := range summary[1:] {
			next := summaryLine + " · " + item
			if lipgloss.Width(next) >= width {
				lines = append(lines, summaryLine)
				summaryLine = item
			} else {
				summaryLine = next
			}
		}
		lines = append(lines, summaryLine)
	}
	if finished || height-len(lines) >= 5 {
		lines = append(lines, "", Muted(t.renderer).Render(tableColumns(width, "SOURCE", "TARGET", "STATE", "DETAIL")))
	}
	visible := len(t.rows)
	if !finished && visible > height-1-len(lines) {
		visible = max(0, height-2-len(lines))
	}
	for i, row := range t.rows[:visible] {
		status := t.statuses[i]
		phase := tablePhase(status.phase, finished)
		label, mark, color := tablePhaseStyle(phase)
		state := t.renderer.NewStyle().Foreground(color).Render(mark + " " + label)
		lines = append(lines, tableColumns(width, SingleLine(row.Source), SingleLine(row.Target), state, SingleLine(status.detail)))
	}
	if visible < len(t.rows) {
		lines = append(lines, Muted(t.renderer).Render(fmt.Sprintf("… %d more sources", len(t.rows)-visible)))
	}
	if finished {
		height = len(lines) + 1
	}
	return Fit(strings.Join(lines, "\n"), width, height-1)
}

func tableColumns(width int, source, target, state, detail string) string {
	sourceWidth := min(24, max(5, width/3))
	if width < 52 {
		return tableCell(source, sourceWidth) + state
	}
	sourceWidth = min(24, width/4)
	targetWidth := min(22, width/5)
	line := tableCell(source, sourceWidth) + tableCell(target, targetWidth)
	if width < 75 {
		return line + state
	}
	return line + tableCell(state, 15) + detail
}

func tableCell(value string, columns int) string {
	value = truncate.StringWithTail(value, uint(columns-2), "…")
	return value + strings.Repeat(" ", columns-lipgloss.Width(value))
}

func tablePhase(phase LivePhase, finished bool) LivePhase {
	if finished && phase < LiveReset {
		return liveNotRun
	}
	return phase
}

func tablePhaseStyle(phase LivePhase) (string, string, lipgloss.AdaptiveColor) {
	switch phase {
	case LiveChecking:
		return "Checking", "→", accent
	case LiveWaiting:
		return "Waiting", "·", muted
	case LiveSwitching:
		return "Switching", "→", accent
	case LivePulling:
		return "Pulling", "→", accent
	case LiveReset:
		return "Reset", "✓", outcomeStyles[Success].color
	case LiveSkipped:
		return "Skipped", "–", outcomeStyles[Attention].color
	case LiveFailed:
		return "Failed", "×", outcomeStyles[Failure].color
	default:
		return "Not run", "–", muted
	}
}
