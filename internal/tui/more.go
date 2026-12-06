package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// ── metric range ─────────────────────────────────────────────────────────────

var metricRanges = []string{"1h", "6h", "24h", "7d", "30d"}

func (m Model) nextRange() string {
	for i, r := range metricRanges {
		if r == m.metricRange {
			return metricRanges[(i+1)%len(metricRanges)]
		}
	}
	return metricRanges[0]
}

// ── log search over the history ──────────────────────────────────────────────

const searchSince = "7d"

type searchMsg struct {
	query string
	lines []client.LogLine
}

func (m Model) searchLogs(q string) tea.Cmd {
	pid, name := m.project.ID, m.app.AppName
	return func() tea.Msg {
		h, err := m.api.GetLogHistory(context.Background(), pid, name, searchSince, "", q, logLines)
		if err != nil {
			return errMsg{fmt.Errorf("search logs: %w", err)}
		}
		return searchMsg{query: q, lines: h.Lines}
	}
}

func (m Model) searchKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.Type {
	case tea.KeyEnter:
		m.searching = false
		q := strings.TrimSpace(m.searchInput)
		if q == "" {
			return m, nil
		}
		m = m.stopFollow()
		m.loading = true
		return m, m.searchLogs(q)
	case tea.KeyEsc, tea.KeyCtrlC:
		m.searching, m.searchInput = false, ""
	case tea.KeyBackspace:
		if r := []rune(m.searchInput); len(r) > 0 {
			m.searchInput = string(r[:len(r)-1])
		}
	case tea.KeyRunes, tea.KeySpace:
		m.searchInput += string(k.Runes)
	}
	return m, nil
}

// ── replicas ─────────────────────────────────────────────────────────────────

// replicas are the allocations the loaded logs come from, in order of first
// appearance.
func (m Model) replicas() []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range m.logs {
		if l.Alloc != "" && !seen[l.Alloc] {
			seen[l.Alloc] = true
			out = append(out, l.Alloc)
		}
	}
	return out
}

func (m Model) nextReplica() string {
	rs := append([]string{""}, m.replicas()...)
	for i, r := range rs {
		if r == m.replica {
			return rs[(i+1)%len(rs)]
		}
	}
	return ""
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// ── activity ─────────────────────────────────────────────────────────────────

// activity is a command the TUI ran, and how it ended.
type activity struct {
	at   time.Time
	cmd  string
	err  error
	done bool
}

const maxActivity = 100

func (m Model) record(args []string) Model {
	m.activity = append(m.activity, activity{at: time.Now(), cmd: strings.Join(args, " ")})
	if len(m.activity) > maxActivity {
		m.activity = m.activity[len(m.activity)-maxActivity:]
	}
	return m
}

func (m Model) finish(err error) Model {
	if n := len(m.activity); n > 0 && !m.activity[n-1].done {
		m.activity[n-1].err, m.activity[n-1].done = err, true
	}
	return m
}

func (m Model) viewActivity(b *strings.Builder) {
	b.WriteString(titleStyle.Render("Activity") + dimStyle.Render("  what this session ran, newest first") + "\n\n")
	if len(m.activity) == 0 {
		b.WriteString(dimStyle.Render("Nothing run yet.") + "\n")
	}
	for i := len(m.activity) - 1; i >= 0 && len(m.activity)-i <= m.room()+6; i-- {
		a := m.activity[i]
		res := dimStyle.Render("running")
		switch {
		case a.done && a.err == nil:
			res = okStyle.Render("ok")
		case a.done:
			res = badStyle.Render(a.err.Error())
		}
		fmt.Fprintf(b, "%s  heroctl %s  %s\n", dimStyle.Render(a.at.Format(time.TimeOnly)), a.cmd, res)
	}
}

// ── tabs by mouse ────────────────────────────────────────────────────────────

// tabsLine is the screen line of the tabs.
const tabsLine = 2

// tabAt is the tab under column x of the tabs line, or -1.
func (m Model) tabAt(x int) int {
	pos := 0
	for i, n := range m.tabNames() {
		w := len([]rune(n)) + 2
		if i < 9 {
			w += 2 // "1 "
		}
		if x >= pos && x < pos+w {
			return i
		}
		pos += w
	}
	return -1
}

// ── width ────────────────────────────────────────────────────────────────────

// fit cuts every line to the terminal's width, so long ones do not wrap and
// push the screen around.
func (m Model) fit(s string) string {
	if m.width <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, m.width, "…")
	}
	return strings.Join(lines, "\n")
}
