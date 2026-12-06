package tui

import (
	"errors"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// runAction carries out a view action.
func (m Model) runAction(a action) (tea.Model, tea.Cmd) {
	if a.open {
		row := m.rowKey()
		if row == "" || m.opt.Open == nil {
			m.err = errors.New("select a row first")
			return m, nil
		}
		if err := m.opt.Open("https://" + row); err != nil {
			m.err = err
		} else {
			m.notice = "Opened https://" + row
		}
		return m, nil
	}
	if a.console {
		row := m.rowKey()
		if row == "" || m.opt.Console == nil {
			m.err = errors.New("select a row first")
			return m, nil
		}
		cmd := m.opt.Console(m.project.Name, row, "sandbox")
		return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return consoleDoneMsg{err} })
	}
	args, err := m.expand(a.args)
	if err != nil {
		m.err = err
		return m, nil
	}
	if a.edit {
		m.pal = editLine(strings.Join(args, " ") + " ")
		return m, nil
	}
	if a.confirm {
		m.confirm, m.pending, m.notice = "run", args, ""
		return m, nil
	}
	m = m.record(args)
	return m, m.runArgs(args)
}

func (m Model) runArgs(args []string) tea.Cmd {
	if m.opt.Run == nil {
		return nil
	}
	return tea.ExecProcess(m.opt.Run(args), func(err error) tea.Msg { return commandDoneMsg{err} })
}

func (m Model) viewKey(k tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	v, ok := m.currentView()
	if !ok {
		return m, nil, false
	}
	if v.name == filesView {
		if next, cmd, ok := m.filesKey(k); ok {
			return next, cmd, true
		}
	}
	for _, a := range v.actions {
		if k.String() == a.key {
			next, cmd := m.runAction(a)
			return next, cmd, true
		}
	}
	return m, nil, false
}

func (m Model) viewHelp() string {
	v, ok := m.currentView()
	if !ok {
		return ""
	}
	var parts []string
	for _, a := range v.actions {
		parts = append(parts, a.key+" "+a.label)
	}
	return strings.Join(parts, " · ")
}

func (m Model) renderView(b *strings.Builder) {
	if m.vw.err != nil {
		for _, l := range m.vw.text {
			b.WriteString(badStyle.Render(l) + "\n")
		}
		if len(m.vw.text) == 0 {
			b.WriteString(badStyle.Render(m.vw.err.Error()) + "\n")
		}
		return
	}
	if m.vw.header == "" {
		for _, l := range m.vw.text {
			if m.match(l) {
				b.WriteString(l + "\n")
			}
		}
		if len(m.vw.text) == 0 && !m.loading {
			b.WriteString(dimStyle.Render("Nothing here.") + "\n")
		}
		return
	}
	b.WriteString(dimStyle.Render("  "+m.vw.header) + "\n")
	rows := m.visibleRows()
	start := m.viewStart(len(rows))
	for i := start; i < len(rows) && i < start+m.room(); i++ {
		b.WriteString(m.rowAt(i, m.vw.cursor, rows[i].text) + "\n")
	}
	if len(rows) == 0 {
		b.WriteString(dimStyle.Render("  no match") + "\n")
	}
}

// viewStart is the first row shown so that the cursor stays on screen.
func (m Model) viewStart(n int) int {
	start := 0
	if m.vw.cursor >= m.room() {
		start = m.vw.cursor - m.room() + 1
	}
	return min(start, max(n-1, 0))
}

func (m Model) rowAt(i, cursor int, text string) string {
	if i == cursor {
		return selStyle.Render("› " + text)
	}
	return "  " + text
}

func (m Model) confirmText() string {
	return fmt.Sprintf("Run heroctl %s? (y/n)", strings.Join(m.pending, " "))
}
