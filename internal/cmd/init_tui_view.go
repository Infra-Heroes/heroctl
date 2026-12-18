package cmd

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The colours are those of heroctl tui.
var (
	initTitleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7C3AED"))
	initSelStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FFFFFF")).Background(lipgloss.Color("#7C3AED"))
	initDimStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#888888"))
	initOKStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#22C55E"))
	initBadStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#EF4444"))
	initBoldStyle  = lipgloss.NewStyle().Bold(true)
	initCaretStyle = lipgloss.NewStyle().Reverse(true)
)

// initPreviewFrom is the width from which the hero.toml fits beside the question.
const initPreviewFrom = 100

func (m initForm) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}

// render fits the form into the window: header, body, help.
func (m initForm) render() string {
	body := max(m.height-4, 1)
	section, help := "Review", "enter write the files · ↑/↓ scroll · esc back · ctrl+c cancel"
	var lines []string
	switch {
	case m.err != nil:
		section, help = "Error", "esc back · ctrl+c cancel"
		lines = m.wrap(m.err.Error(), m.width, initBadStyle)
	case m.q == nil:
		lines = m.previewLines()
		if below := len(lines) - m.scroll - body; below > 0 {
			section += fmt.Sprintf(" (%d more lines below)", below)
		}
		lines = lines[min(m.scroll, len(lines)):]
	case m.width >= initPreviewFrom:
		section, help = m.q.section, m.help()
		left := m.width / 2
		lines = initBeside(m.questionLines(left-2, body), m.previewTail(body), left, m.width)
	default:
		section, help = m.q.section, m.help()
		lines = m.questionLines(m.width, body)
	}
	if len(lines) > body {
		lines = lines[:body]
	}
	for len(lines) < body {
		lines = append(lines, "")
	}
	head := initTitleStyle.Render("heroctl init") + initDimStyle.Render(" · "+section)
	if cost := initCostLine(m.rates, renderInitHeroToml(m.answers)); cost != "" && m.err == nil {
		head += initDimStyle.Render(" · " + cost)
	}
	all := append([]string{head, ""}, lines...)
	all = append(all, "", initDimStyle.Render(help))
	for i := range all {
		all[i] = ansi.Truncate(all[i], m.width, "…")
	}
	return strings.Join(all, "\n")
}

func (m initForm) help() string {
	back := " · esc back · ctrl+c cancel"
	switch {
	case m.q.kind == initYesNo:
		return "←/→ or y/n select · enter next" + back
	case m.q.kind == initChoice:
		return "↑/↓ select · enter next" + back
	case m.q.kind == initList && len(m.input) == 0:
		return "enter next · backspace change last" + back
	case m.q.kind == initList:
		return "enter add" + back
	case len(m.input) == 0 && m.q.def != "":
		return "enter take default · tab edit it" + back
	}
	return "enter next" + back
}

// questionLines is the open question below as many of the answers as fit.
func (m initForm) questionLines(width, rows int) []string {
	var q []string
	for _, n := range m.q.notes {
		q = append(q, m.wrap(n, width, initDimStyle)...)
	}
	q = append(q, m.wrap(m.q.label, width, initBoldStyle)...)
	switch m.q.kind {
	case initYesNo:
		q = append(q, "  "+m.option(0)+" "+m.option(1))
	case initChoice:
		for i := range m.q.options {
			q = append(q, "  "+m.option(i))
		}
	default:
		for _, it := range initTail(m.items, max(rows-len(q)-4, 1)) {
			q = append(q, initOKStyle.Render("  + ")+it)
		}
		q = append(q, "> "+m.inputLine(width-3))
	}
	if m.reason != "" {
		q = append(q, m.wrap(m.reason, width, initBadStyle)...)
	}
	var past []string
	for _, g := range m.given {
		value := g.text
		if g.q.kind == initList {
			value = strings.Join(g.items, ", ")
		}
		if value == "" {
			value = "-"
		}
		label := g.q.label
		for _, end := range []string{" (", ", ", ": ", " that "} { // the question without its explanation
			label, _, _ = strings.Cut(label, end)
		}
		past = append(past, initOKStyle.Render("✓ ")+initDimStyle.Render(label+": ")+value)
	}
	past = initTail(past, rows-len(q)-1)
	if len(past) > 0 {
		past = append(past, "")
	}
	for i := range past {
		past[i] = ansi.Truncate(past[i], width, "…")
	}
	return append(past, q...)
}

func (m initForm) option(i int) string {
	if i == m.cursor {
		return initSelStyle.Render(" " + m.q.options[i] + " ")
	}
	return " " + m.q.options[i] + " "
}

// inputLine shows the typed text around the cursor, or the default when it is empty.
func (m initForm) inputLine(width int) string {
	if len(m.input) == 0 {
		return initCaretStyle.Render(" ") + initDimStyle.Render(m.q.def)
	}
	from := max(0, m.pos-max(width-2, 1))
	under, after := " ", ""
	if m.pos < len(m.input) {
		under, after = string(m.input[m.pos]), string(m.input[m.pos+1:])
	}
	return string(m.input[from:m.pos]) + initCaretStyle.Render(under) + after
}

func (m initForm) wrap(s string, width int, st lipgloss.Style) []string {
	lines := strings.Split(ansi.Wrap(s, max(width, 10), ""), "\n")
	for i := range lines {
		lines[i] = st.Render(lines[i])
	}
	return lines
}

func (m initForm) reviewRows() int { return max(m.height-4, 1) }

// previewLines is the hero.toml of the answers so far.
func (m initForm) previewLines() []string {
	lines := strings.Split(strings.TrimRight(renderInitHeroToml(m.answers), "\n"), "\n")
	for i, l := range lines {
		switch {
		case strings.HasPrefix(l, "#"):
			lines[i] = initDimStyle.Render(l)
		case strings.HasPrefix(l, "["):
			lines[i] = initTitleStyle.Render(l)
		}
	}
	return lines
}

// previewTail is the end of the preview, where the newest settings are.
func (m initForm) previewTail(rows int) []string {
	return append([]string{initDimStyle.Render("hero.toml")}, initTail(m.previewLines(), rows-1)...)
}

func initTail(lines []string, n int) []string {
	if n <= 0 {
		return nil
	}
	if len(lines) <= n {
		return lines
	}
	hidden := len(lines) - n + 1
	return append([]string{initDimStyle.Render(fmt.Sprintf("  … %d more", hidden))}, lines[hidden:]...)
}

// initBeside puts right next to left, from column at on.
func initBeside(left, right []string, at, width int) []string {
	out := make([]string, max(len(left), len(right)))
	for i := range out {
		l, r := "", ""
		if i < len(left) {
			l = ansi.Truncate(left[i], at-2, "…")
		}
		if i < len(right) {
			r = ansi.Truncate(right[i], width-at-2, "…")
		}
		out[i] = l + strings.Repeat(" ", max(at-2-ansi.StringWidth(l), 0)) + initDimStyle.Render("│ ") + r
	}
	return out
}
