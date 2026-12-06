package tui

import (
	"errors"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func (m Model) key(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.confirm != "" {
		return m.confirmKey(k)
	}
	if m.showHelp || m.showActivity {
		m.showHelp, m.showActivity = false, false
		return m, nil
	}
	if m.searching {
		return m.searchKey(k)
	}
	if m.orgs.open {
		return m.orgKey(k)
	}
	if m.pal.open {
		return m.paletteKey(k)
	}
	if m.filtering {
		return m.filterKey(k)
	}
	if next, cmd, ok := m.tabKey(k); ok {
		return next, cmd
	}
	if next, cmd, ok := m.viewKey(k); ok {
		return next, cmd
	}
	switch k.String() {
	case "ctrl+c", "q":
		m = m.stopFollow()
		return m, tea.Quit
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "pgup":
		m.move(-10)
	case "pgdown":
		m.move(10)
	case "enter", "right", "l":
		if _, ok := m.currentView(); ok || m.screen == screenApp {
			return m, nil
		}
		return m.open()
	case "esc", "left", "h", "backspace":
		if m.screen == screenApp && (m.logSearch != "" || m.replica != "") {
			m.logSearch, m.replica, m.loading = "", "", true
			return m, m.loadApp()
		}
		if m.filter != "" {
			m.filter, m.cursor, m.vw.cursor = "", 0, 0
			return m, nil
		}
		return m.back()
	case "?":
		m.showHelp = true
	case "H":
		m.showActivity = true
	case "O":
		if m.opt.SwitchOrg == nil {
			return m, nil
		}
		m.loading = true
		return m, m.loadOrgs()
	case ":":
		m.pal = palette{open: true}
	case "!":
		m.pal = editLine("")
	case "/":
		m.filtering, m.filter, m.cursor, m.scroll, m.vw.cursor = true, "", 0, 0, 0
	case "r":
		m.loading, m.notice = true, ""
		return m, m.reload()
	case "y":
		return m.copy(), nil
	}
	switch m.screen {
	case screenApp:
		return m.appKey(k)
	case screenApps:
		return m.appsKey(k)
	default:
		return m.projectsKey(k)
	}
}

func (m Model) confirmKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	action, args := m.confirm, m.pending
	m.confirm, m.pending = "", nil
	if k.String() != "y" {
		m.notice = "Cancelled"
		return m, nil
	}
	m.notice = ""
	switch action {
	case "console":
		m.loading = true
		return m, m.enableExec()
	case "run":
		m = m.record(args)
		return m, m.runArgs(args)
	}
	m.loading = true
	return m, m.restart()
}

// tabKey switches tabs: tab and shift+tab everywhere, digits pick one, and
// on an app left and right too.
func (m Model) tabKey(k tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	n := len(m.tabNames())
	t := m.tab
	switch s := k.String(); {
	case s == "tab":
		t = (t + 1) % n
	case s == "shift+tab":
		t = (t + n - 1) % n
	case len(s) == 1 && s[0] >= '1' && s[0] <= '9' && int(s[0]-'1') < n:
		t = int(s[0] - '1')
	case m.screen == screenApp && (s == "right" || s == "l"):
		t = (t + 1) % n
	case m.screen == screenApp && (s == "left" || s == "h"):
		t = (t + n - 1) % n
	default:
		return m, nil, false
	}
	next, cmd := m.setTab(t)
	return next, cmd, true
}

func (m Model) setTab(t int) (Model, tea.Cmd) {
	if t == m.tab {
		return m, nil
	}
	m.tab, m.scroll, m.cursor, m.err, m.notice = t, 0, 0, nil, ""
	m.vw = viewState{}
	if _, ok := m.currentView(); ok {
		m.loading = true
		return m, m.loadView()
	}
	if m.screen == screenProjects && m.tab == 1 {
		m.loading = true
		return m, m.loadAll()
	}
	return m, nil
}

// projectsKey handles the keys of the project list.
func (m Model) projectsKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.tab != 0 {
		return m, nil
	}
	switch k.String() {
	case "n":
		m.pal = editLine("projects create ")
	case "D":
		if ps := m.visibleProjects(); len(ps) > 0 {
			m.confirm, m.pending = "run", []string{"projects", "delete", ps[clamp(m.cursor, len(ps))].Name}
		}
	}
	return m, nil
}

// appsKey handles the keys of a project's app list.
func (m Model) appsKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.tab != 0 {
		return m, nil
	}
	switch k.String() {
	case "+":
		m.confirm, m.pending = "run", []string{"deploy", "--project", m.project.Name}
	case "n":
		m.pal = editLine("sandbox create NAME --project " + m.project.Name + " ")
	}
	return m, nil
}

// appKey handles the keys that act on the open app.
func (m Model) appKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "a":
		m.auto = !m.auto
		m.notice = "Auto refresh off"
		if m.auto {
			m.notice = "Auto refresh on"
		}
	case "m":
		m.metricRange, m.tab, m.loading = m.nextRange(), tabMetrics, true
		return m, m.loadApp()
	case "S":
		m.searching, m.searchInput = true, ""
	case "p":
		m.replica, m.scroll = m.nextReplica(), 0
		m.notice = "All replicas"
		if m.replica != "" {
			m.notice = "Replica " + short(m.replica)
		}
	case "f":
		if m.follow != nil {
			m = m.stopFollow()
			m.notice = "Live logs stopped"
			return m, nil
		}
		m.tab, m.scroll = tabLogs, 0
		return m.startFollow()
	case "R":
		m.confirm, m.notice = "restart", ""
	case "s":
		m.confirm, m.pending = "run", m.appArgs("deployments", "start")
	case "x":
		m.confirm, m.pending = "run", m.appArgs("deployments", "stop")
	case "D":
		m.confirm, m.pending = "run", m.appArgs("deployments", "delete")
	case "u":
		m.pal = editLine(fmt.Sprintf("deployments update %s --project %s --cpu %d --memory %d ", m.app.AppName, m.project.Name, m.app.CPU, m.app.MemoryMB))
	case "c":
		if m.opt.Console == nil {
			return m, nil
		}
		// Sandboxes always allow a console; an app may have it switched off.
		if m.app.Kind != "sandbox" && !m.app.ExecEnabled {
			m.confirm, m.notice = "console", ""
			return m, nil
		}
		return m, m.console()
	case "o":
		if m.app.Hostname == "" || m.opt.Open == nil {
			m.err = errors.New("this app has no public address")
			return m, nil
		}
		if err := m.opt.Open("https://" + m.app.Hostname); err != nil {
			m.err = err
		} else {
			m.notice, m.err = "Opened https://"+m.app.Hostname, nil
		}
	}
	return m, nil
}

func (m Model) appArgs(args ...string) []string {
	return append(args, m.app.AppName, "--project", m.project.Name)
}

func (m Model) filterKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.Type {
	case tea.KeyEnter:
		m.filtering = false
	case tea.KeyEsc, tea.KeyCtrlC:
		m.filtering, m.filter = false, ""
	case tea.KeyBackspace:
		if r := []rune(m.filter); len(r) > 0 {
			m.filter = string(r[:len(r)-1])
		}
	case tea.KeyRunes, tea.KeySpace:
		m.filter += string(k.Runes)
	}
	m.cursor, m.scroll = 0, 0
	return m, nil
}

// move shifts the cursor in a list, or scrolls the app screen (up is back
// in time).
func (m *Model) move(d int) {
	if _, ok := m.currentView(); ok {
		m.vw.cursor = clamp(m.vw.cursor+d, len(m.visibleRows()))
		return
	}
	if m.screen == screenApp {
		// Logs run oldest to newest, events newest first: both scroll
		// back in time with up and down respectively.
		if m.tab == tabEvents {
			m.scroll += d
		} else {
			m.scroll -= d
		}
		if m.scroll < 0 {
			m.scroll = 0
		}
		return
	}
	m.cursor = clamp(m.cursor+d, m.listLen())
}

func (m Model) listLen() int {
	switch m.screen {
	case screenProjects:
		if m.tab == 1 {
			return len(m.visibleAll())
		}
		return len(m.visibleProjects())
	case screenApps:
		return len(m.visibleApps())
	}
	return 0
}

func (m Model) open() (tea.Model, tea.Cmd) {
	if m.screen == screenProjects && m.tab == 1 {
		return m.openFromAll()
	}
	switch m.screen {
	case screenProjects:
		ps := m.visibleProjects()
		if len(ps) == 0 {
			return m, nil
		}
		m.project = ps[m.cursor]
		m.screen, m.cursor, m.apps, m.loading, m.notice, m.filter = screenApps, 0, nil, true, "", ""
		return m, m.loadApps()
	case screenApps:
		ds := m.visibleApps()
		if len(ds) == 0 {
			return m, nil
		}
		m.app = ds[m.cursor]
		m.screen, m.status, m.logs, m.events, m.metrics = screenApp, nil, nil, nil, nil
		m.loading, m.notice, m.filter, m.scroll, m.tab = true, "", "", 0, tabLogs
		return m, m.loadApp()
	}
	return m, nil
}

func (m Model) back() (tea.Model, tea.Cmd) {
	m.notice, m.err = "", nil
	m = m.stopFollow()
	if m.screen != screenApp && m.tab != 0 {
		m, cmd := m.setTab(0)
		return m, cmd
	}
	m.tab, m.vw = 0, viewState{}
	switch m.screen {
	case screenApp:
		m.screen = screenApps
		m.cursor = indexOf(m.apps, m.app.AppName)
	case screenApps:
		m.screen, m.cursor = screenProjects, 0
		for i, p := range m.projects {
			if p.ID == m.project.ID {
				m.cursor = i
			}
		}
	}
	return m, nil
}

func (m Model) match(s string) bool {
	return m.filter == "" || strings.Contains(strings.ToLower(s), strings.ToLower(m.filter))
}

func (m Model) visibleProjects() []client.Project {
	var out []client.Project
	for _, p := range m.projects {
		if m.match(p.Name) {
			out = append(out, p)
		}
	}
	return out
}

func (m Model) visibleApps() []client.Deployment {
	var out []client.Deployment
	for _, d := range m.apps {
		if m.match(d.AppName + " " + d.Kind + " " + d.Status + " " + d.Hostname) {
			out = append(out, d)
		}
	}
	return out
}

func (m Model) visibleLogs() []client.LogLine {
	var out []client.LogLine
	for _, l := range m.logs {
		if m.match(l.Text) && (m.replica == "" || l.Alloc == m.replica) {
			out = append(out, l)
		}
	}
	return out
}

func clamp(i, n int) int {
	if i >= n {
		i = n - 1
	}
	if i < 0 {
		i = 0
	}
	return i
}

func indexOf(ds []client.Deployment, name string) int {
	for i, d := range ds {
		if d.AppName == name {
			return i
		}
	}
	return 0
}
