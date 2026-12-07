package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

var (
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7C3AED"))
	selStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FFFFFF")).Background(lipgloss.Color("#7C3AED"))
	tabStyle   = lipgloss.NewStyle().Padding(0, 1)
	dimStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#888888"))
	okStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#22C55E"))
	badStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#EF4444"))
	warnStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#EAB308"))
)

// View renders the current screen.
func (m Model) View() tea.View {
	v := tea.NewView(m.fit(m.render()))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

func (m Model) render() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	if m.showActivity {
		m.viewActivity(&b)
		b.WriteString("\n" + dimStyle.Render("any key closes"))
		return b.String()
	}
	if m.showHelp {
		b.WriteString(helpText + "\n" + dimStyle.Render("any key closes"))
		return b.String()
	}
	if m.orgs.open {
		m.viewOrgs(&b)
		b.WriteString("\n" + m.statusLine() + dimStyle.Render("↑/↓ select · enter switch · esc close"))
		return b.String()
	}
	if m.pal.open {
		m.viewPalette(&b)
		help := "type to search · ↑/↓ select · enter edit · esc close"
		if m.pal.editing {
			help = "←/→ move · tab next part · ↑/↓ history · ctrl+u clear · enter run · esc back"
		}
		b.WriteString("\n" + m.statusLine() + dimStyle.Render(help))
		return b.String()
	}
	b.WriteString(m.tabs() + "\n\n")
	switch _, isView := m.currentView(); {
	case isView:
		m.renderView(&b)
	case m.screen == screenProjects && m.tab == 1:
		m.viewAll(&b)
	case m.screen == screenProjects:
		m.viewProjects(&b)
	case m.screen == screenApps:
		m.viewApps(&b)
	default:
		m.viewApp(&b)
	}
	b.WriteString("\n" + m.statusLine() + m.wrapHelp(m.help()))
	return b.String()
}

func (m Model) header() string {
	h := titleStyle.Render("heroctl")
	if m.org != "" {
		h += "  " + m.org
	}
	if m.balance != "" {
		h += dimStyle.Render("  balance ") + m.balance
	}
	return h + dimStyle.Render("  "+m.breadcrumb())
}

func (m Model) statusLine() string {
	switch {
	case m.filtering:
		return warnStyle.Render("/"+m.filter+"█") + "\n"
	case m.searching:
		return warnStyle.Render("search the last 7 days: "+m.searchInput+"█") + "\n"
	case m.loading:
		return dimStyle.Render("loading …") + "\n"
	case m.err != nil:
		return badStyle.Render("Error: "+m.err.Error()) + "\n"
	case m.confirm == "restart":
		return warnStyle.Render(fmt.Sprintf("Restart %s? (y/n)", m.app.AppName)) + "\n"
	case m.confirm == "run":
		return warnStyle.Render(m.confirmText()) + "\n"
	case m.confirm == "console":
		return warnStyle.Render(fmt.Sprintf("Console access is off for %s. Turn it on and open a console? (y/n)", m.app.AppName)) + "\n"
	case m.notice != "":
		return okStyle.Render(m.notice) + "\n"
	case m.filter != "":
		return dimStyle.Render("filter: "+m.filter+" (esc clears)") + "\n"
	}
	return ""
}

func (m Model) breadcrumb() string {
	switch m.screen {
	case screenApps:
		return "› " + m.project.Name
	case screenApp:
		return "› " + m.project.Name + " › " + m.app.AppName
	}
	return "› projects"
}

func (m Model) help() string {
	nav := "tab view · ↑/↓ select · : commands · / filter · r reload · y copy · H activity · O org · ? help · q quit"
	if acts := m.viewHelp(); acts != "" {
		return acts + "\n" + nav
	}
	switch {
	case m.screen == screenApp:
		auto := "off"
		if m.auto {
			auto = "on"
		}
		live := "f live"
		if m.follow != nil {
			live = "f stop live"
		}
		return "c console · " + live + " · S search · p replica · m range (" + m.metricRange + ") · R restart · s start · x stop · u scale · D delete · o open · a auto (" + auto + ")\n" +
			"←/→ view · ↑/↓ scroll · : commands · / filter · r reload · y copy · H activity · O org · ? help · esc back · q quit"
	case m.screen == screenApps && m.tab == 0:
		return "enter open · + deploy here · n new sandbox\n" + nav
	case m.screen == screenProjects && m.tab == 0:
		return "enter open · n new project · D delete\n" + nav
	}
	return "enter open\n" + nav
}

func (m Model) viewProjects(b *strings.Builder) {
	ps := m.visibleProjects()
	if len(ps) == 0 && !m.loading {
		b.WriteString(dimStyle.Render("No projects.") + "\n")
	}
	for i, p := range ps {
		b.WriteString(m.row(i, p.Name) + "\n")
	}
}

func (m Model) viewApps(b *strings.Builder) {
	ds := m.visibleApps()
	if len(ds) == 0 && !m.loading {
		b.WriteString(dimStyle.Render("No apps in this project.") + "\n")
	}
	for i, d := range ds {
		kind := d.Kind
		if kind == "" {
			kind = "app"
		}
		line := fmt.Sprintf("%-24s %-8s %-10s %d CPU %5d MB", d.AppName, kind, statusText(d.Status), d.CPU, d.MemoryMB)
		if d.Hostname != "" {
			line += dimStyle.Render("  " + d.Hostname)
		}
		b.WriteString(m.row(i, line) + "\n")
	}
}

func (m Model) viewApp(b *strings.Builder) {
	d := m.app
	fmt.Fprintf(b, "Status   %s", statusText(d.Status))
	if m.status != nil {
		health := badStyle.Render("unhealthy")
		if m.status.Healthy {
			health = okStyle.Render("healthy")
		}
		fmt.Fprintf(b, "  runtime %s, %s", m.status.NomadStatus, health)
	}
	b.WriteString("\n")
	fmt.Fprintf(b, "Image    %s\n", d.Image)
	fmt.Fprintf(b, "Size     %d CPU, %d MB, replicas %d to %d\n", d.CPU, d.MemoryMB, d.MinReplicas, d.MaxReplicas)
	if d.Hostname != "" {
		fmt.Fprintf(b, "URL      https://%s\n", d.Hostname)
	}
	if !m.updated.IsZero() {
		b.WriteString(dimStyle.Render("updated "+m.updated.Format(time.TimeOnly)) + "\n")
	}
	b.WriteString("\n")
	switch m.tab {
	case tabEvents:
		m.viewEvents(b)
	case tabMetrics:
		m.viewMetrics(b)
	default:
		m.viewLogs(b)
	}
}

func (m Model) tabs() string {
	names := m.tabNames()
	parts := make([]string, len(names))
	for i, n := range names {
		label := n
		if i < 9 {
			label = fmt.Sprintf("%d %s", i+1, n)
		}
		if i == m.tab {
			parts[i] = selStyle.Render(" " + label + " ")
		} else {
			parts[i] = tabStyle.Render(dimStyle.Render(label))
		}
	}
	return strings.Join(parts, "")
}

// room is how many lines of a tab fit the terminal.
func (m Model) room() int {
	r := m.height - 16
	if r < 5 {
		r = 5
	}
	return r
}

// window returns the slice bounds of n lines that fit the room, scrolled up
// from the newest by m.scroll.
func (m Model) window(n int) (int, int) {
	end := n - m.scroll
	if end < 1 {
		end = min(1, n)
	}
	start := end - m.room()
	if start < 0 {
		start = 0
	}
	return start, end
}

func (m Model) viewLogs(b *strings.Builder) {
	var tags []string
	if m.logSearch != "" {
		tags = append(tags, "search \""+m.logSearch+"\" in the last 7 days")
	}
	if m.replica != "" {
		tags = append(tags, "replica "+short(m.replica))
	}
	if m.follow != nil {
		tags = append(tags, "live")
	}
	if len(tags) > 0 {
		b.WriteString(warnStyle.Render(strings.Join(tags, " · ")+"  (esc clears)") + "\n")
	}
	several := len(m.replicas()) > 1
	logs := m.visibleLogs()
	if len(logs) == 0 {
		b.WriteString(dimStyle.Render("No logs.") + "\n")
		return
	}
	start, end := m.window(len(logs))
	for _, l := range logs[start:end] {
		prefix := l.Time.Local().Format(time.TimeOnly)
		if several {
			prefix += " " + short(l.Alloc)
		}
		b.WriteString(dimStyle.Render(prefix) + " " + l.Text + "\n")
	}
	if m.scroll > 0 {
		b.WriteString(dimStyle.Render(fmt.Sprintf("… %d newer lines below", len(logs)-end)) + "\n")
	}
}

func (m Model) viewEvents(b *strings.Builder) {
	var shown, skipped int
	for _, e := range m.events {
		line := fmt.Sprintf("%-20s %-12s %s", shortTime(e.CreatedAt), e.Action, outcomeText(e.Outcome))
		if e.Detail != "" {
			line += "  " + e.Detail
		}
		if e.Actor != "" {
			line += dimStyle.Render("  by " + e.Actor)
		}
		if !m.match(line) {
			continue
		}
		if skipped < m.scroll {
			skipped++
			continue
		}
		if shown == m.room() {
			break
		}
		b.WriteString(line + "\n")
		shown++
	}
	if shown == 0 {
		b.WriteString(dimStyle.Render("No events.") + "\n")
	}
}

func (m Model) viewMetrics(b *strings.Builder) {
	if m.metrics == nil || len(m.metrics.Series) == 0 {
		b.WriteString(dimStyle.Render("No metrics.") + "\n")
		return
	}
	fmt.Fprintf(b, "%s, %d replica(s)\n", dimStyle.Render("last "+m.metrics.Range), m.metrics.Allocations)
	for _, s := range m.metrics.Series {
		if !m.match(s.Name) || len(s.Points) == 0 {
			continue
		}
		vals := make([]float64, len(s.Points))
		for i, p := range s.Points {
			vals[i] = p.V
		}
		fmt.Fprintf(b, "%-28s %12s  %s\n", s.Name, m.opt.Format(vals[len(vals)-1], s.Unit), m.opt.Spark(vals, 40))
	}
}

func (m Model) row(i int, text string) string {
	if i == m.cursor {
		return selStyle.Render("› " + text)
	}
	return "  " + text
}

func statusText(s string) string {
	switch strings.ToLower(s) {
	case "running", "healthy", "successful":
		return okStyle.Render(s)
	case "failed", "dead", "error":
		return badStyle.Render(s)
	case "":
		return dimStyle.Render("unknown")
	}
	return warnStyle.Render(s)
}

func outcomeText(s string) string {
	switch strings.ToLower(s) {
	case "ok", "success", "succeeded":
		return okStyle.Render(s)
	case "failed", "error", "denied":
		return badStyle.Render(s)
	}
	return s
}

func shortTime(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

// wrapHelp breaks the key help at the terminal's width instead of cutting it.
func (m Model) wrapHelp(h string) string {
	if m.width <= 0 {
		return dimStyle.Render(h)
	}
	return dimStyle.Width(m.width).Render(h)
}
