package tui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// ── all apps across projects ─────────────────────────────────────────────────

type allRow struct {
	project client.Project
	app     client.Deployment
}

type allMsg []allRow

func (m Model) loadAll() tea.Cmd {
	projects := m.projects
	return func() tea.Msg {
		var rows []allRow
		for _, p := range projects {
			ds, err := m.api.ListDeployments(context.Background(), p.ID)
			if err != nil {
				return errMsg{fmt.Errorf("%s: %w", p.Name, err)}
			}
			for _, d := range latestPerApp(ds) {
				rows = append(rows, allRow{project: p, app: d})
			}
		}
		return allMsg(rows)
	}
}

func (m Model) visibleAll() []allRow {
	var out []allRow
	for _, r := range m.all {
		if m.match(r.project.Name + " " + r.app.AppName + " " + r.app.Status + " " + r.app.Kind + " " + r.app.Hostname) {
			out = append(out, r)
		}
	}
	return out
}

func (m Model) viewAll(b *strings.Builder) {
	rows := m.visibleAll()
	b.WriteString(dimStyle.Render(fmt.Sprintf("  %-20s %-24s %-8s %-10s %s", "PROJECT", "APP", "KIND", "STATUS", "ADDRESS")) + "\n")
	if len(rows) == 0 && !m.loading {
		b.WriteString(dimStyle.Render("  No apps.") + "\n")
	}
	for i, r := range rows {
		kind := r.app.Kind
		if kind == "" {
			kind = "app"
		}
		line := fmt.Sprintf("%-20s %-24s %-8s %-10s %s", r.project.Name, r.app.AppName, kind, statusText(r.app.Status), r.app.Hostname)
		b.WriteString(m.row(i, line) + "\n")
	}
}

func (m Model) openFromAll() (tea.Model, tea.Cmd) {
	rows := m.visibleAll()
	if len(rows) == 0 {
		return m, nil
	}
	r := rows[clamp(m.cursor, len(rows))]
	m.project, m.app = r.project, r.app
	m.screen, m.tab, m.filter, m.scroll, m.loading, m.notice = screenApp, tabLogs, "", 0, true, ""
	m.status, m.logs, m.events, m.metrics = nil, nil, nil, nil
	return m, tea.Batch(m.loadApps(), m.loadApp())
}

// ── live logs ────────────────────────────────────────────────────────────────

// follower streams an app's logs while "f" is on.
type follower struct {
	cancel context.CancelFunc
	lines  chan string
}

type logLineMsg struct {
	f    *follower
	text string
}
type followEndMsg struct {
	f   *follower
	err error
}

const maxLogs = 5000

func (m Model) startFollow() (Model, tea.Cmd) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &follower{cancel: cancel, lines: make(chan string, 256)}
	m.follow = f
	pid, name := m.project.ID, m.app.AppName
	go func() {
		defer close(f.lines)
		body, err := m.api.StreamLogs(ctx, pid, name, true)
		if err != nil {
			f.lines <- "\x00" + err.Error()
			return
		}
		defer func() { _ = body.Close() }()
		r := bufio.NewReader(body)
		for {
			line, err := r.ReadString('\n')
			if line != "" {
				select {
				case f.lines <- strings.TrimRight(line, "\r\n"):
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	m.notice = "Following live logs (f stops)"
	return m, waitLine(f)
}

func waitLine(f *follower) tea.Cmd {
	return func() tea.Msg {
		line, ok := <-f.lines
		if !ok {
			return followEndMsg{f: f}
		}
		if strings.HasPrefix(line, "\x00") {
			return followEndMsg{f: f, err: errors.New(line[1:])}
		}
		return logLineMsg{f: f, text: line}
	}
}

func (m Model) stopFollow() Model {
	if m.follow != nil {
		m.follow.cancel()
		m.follow = nil
	}
	return m
}

func (m Model) onLogLine(msg logLineMsg) (tea.Model, tea.Cmd) {
	if msg.f != m.follow {
		return m, nil // a stream that was stopped
	}
	m.logs = append(m.logs, client.LogLine{Time: time.Now(), Text: msg.text})
	if len(m.logs) > maxLogs {
		m.logs = m.logs[len(m.logs)-maxLogs:]
	}
	if m.scroll > 0 {
		m.scroll++ // keep the lines in view while reading back
	}
	return m, waitLine(msg.f)
}

func (m Model) onFollowEnd(msg followEndMsg) (tea.Model, tea.Cmd) {
	if msg.f != m.follow {
		return m, nil
	}
	m.follow = nil
	if msg.err != nil {
		m.err = fmt.Errorf("live logs: %w", msg.err)
	} else {
		m.notice = "Live logs ended"
	}
	return m, nil
}

// ── mouse ────────────────────────────────────────────────────────────────────

// bodyTop is the screen line of the first list row: header, blank line, tabs,
// blank line.
const bodyTop = 4

func (m Model) mouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.pal.open || m.orgs.open || m.showHelp || m.confirm != "" {
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			m.move(-1)
		case tea.MouseWheelDown:
			m.move(1)
		}
	case tea.MouseReleaseMsg:
		if msg.Button != tea.MouseLeft {
			return m, nil
		}
		return m.click(msg.X, msg.Y)
	}
	return m, nil
}

// click handles a left click at column x of screen line y.
func (m Model) click(x, y int) (tea.Model, tea.Cmd) {
	if y == tabsLine {
		if t := m.tabAt(x); t >= 0 {
			return m.setTab(t)
		}
		return m, nil
	}
	row := y - bodyTop
	if _, ok := m.currentView(); ok {
		row += m.viewStart(len(m.visibleRows())) - 1 // the header line
		if row >= 0 && row < len(m.visibleRows()) {
			if row == m.vw.cursor {
				return m, nil
			}
			m.vw.cursor = row
		}
		return m, nil
	}
	if m.screen == screenProjects && m.tab == 1 {
		row-- // header line of the overview
	}
	if m.screen != screenApp && row >= 0 && row < m.listLen() {
		if row == m.cursor {
			return m.open() // a click on the selected row opens it
		}
		m.cursor = row
	}
	return m, nil
}

// ── copy ─────────────────────────────────────────────────────────────────────

// copyValue is what y copies: the selected row's name or id, else the app's
// address or name, else the project's name.
func (m Model) copyValue() string {
	if k := m.rowKey(); k != "" {
		return k
	}
	switch m.screen {
	case screenApp:
		if m.app.Hostname != "" {
			return "https://" + m.app.Hostname
		}
		return m.app.AppName
	case screenApps:
		if d, ok := m.current(); ok {
			return d.AppName
		}
	case screenProjects:
		if m.tab == 1 {
			if rows := m.visibleAll(); len(rows) > 0 {
				return rows[clamp(m.cursor, len(rows))].app.AppName
			}
			return ""
		}
		if ps := m.visibleProjects(); len(ps) > 0 {
			return ps[clamp(m.cursor, len(ps))].Name
		}
	}
	return ""
}

func (m Model) copy() Model {
	v := m.copyValue()
	if v == "" || m.opt.Copy == nil {
		m.err = errors.New("nothing to copy")
		return m
	}
	if err := m.opt.Copy(v); err != nil {
		m.err = fmt.Errorf("copy: %w", err)
		return m
	}
	m.notice, m.err = "Copied "+v, nil
	return m
}
