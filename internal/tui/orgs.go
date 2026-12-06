package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// orgPicker is the list of the caller's organisations to switch between.
type orgPicker struct {
	open   bool
	list   []client.MyOrg
	cursor int
}

type orgsMsg []client.MyOrg
type switchedMsg struct{ name string }
type execOnMsg struct{}

const helpText = `Everywhere
  ↑/↓ or j/k, mouse   move           enter or click   open        esc   back
  tab, 1-9            switch view    /                filter      r     reload
  :                   all heroctl commands, filled in with project and app
  !                   type any heroctl command
  y                   copy name, id or address           O  switch org    q  quit

Org (projects screen)
  Projects, All apps, Ledger (t top up), Payments, Members, Invites, Teams,
  Tokens, Approvals, Audit, Channels; n new project, D delete project

Project
  Apps (+ deploy from this folder, n new sandbox), Sandboxes, Secrets,
  Volumes, Databases, Jobs, Network

App
  Logs, Events, Metrics, Revisions (b roll back), Env, Alerts, Staged
  c console   f live logs   R restart   s start   x stop   u scale
  D delete    o open in browser         a auto refresh on/off

Every change asks first (y/n). The keys of a view are shown at the bottom.
`

func (m Model) loadOrgs() tea.Cmd {
	return func() tea.Msg {
		orgs, err := m.api.ListMyOrgs(context.Background())
		if err != nil {
			return errMsg{err}
		}
		return orgsMsg(orgs)
	}
}

func (m Model) switchOrg(o client.MyOrg) tea.Cmd {
	return func() tea.Msg {
		if err := m.opt.SwitchOrg(o); err != nil {
			return errMsg{err}
		}
		return switchedMsg{o.Name}
	}
}

func (m Model) enableExec() tea.Cmd {
	pid, name := m.project.ID, m.app.AppName
	return func() tea.Msg {
		if err := m.api.SetExecEnabled(context.Background(), pid, name, true); err != nil {
			return errMsg{fmt.Errorf("console access: %w", err)}
		}
		return execOnMsg{}
	}
}

func (m Model) console() tea.Cmd {
	cmd := m.opt.Console(m.project.Name, m.app.AppName, m.app.Kind)
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return consoleDoneMsg{err} })
}

func (m Model) orgKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc", "q", "ctrl+c":
		m.orgs = orgPicker{}
	case "up", "k":
		m.orgs.cursor = clamp(m.orgs.cursor-1, len(m.orgs.list))
	case "down", "j":
		m.orgs.cursor = clamp(m.orgs.cursor+1, len(m.orgs.list))
	case "enter":
		if len(m.orgs.list) == 0 {
			return m, nil
		}
		o := m.orgs.list[m.orgs.cursor]
		m.orgs = orgPicker{}
		m.loading = true
		return m, m.switchOrg(o)
	}
	return m, nil
}

func (m Model) viewOrgs(b *strings.Builder) {
	b.WriteString(titleStyle.Render("Switch org") + "\n\n")
	if len(m.orgs.list) == 0 {
		b.WriteString(dimStyle.Render("You belong to no org.") + "\n")
	}
	for i, o := range m.orgs.list {
		line := fmt.Sprintf("%-24s %-8s", o.Name, o.Role)
		if o.Current {
			line += okStyle.Render("  in use")
		}
		if i == m.orgs.cursor {
			line = selStyle.Render("M-bM-^@M-: "+fmt.Sprintf("%-24s %-8s", o.Name, o.Role)) + strings.TrimPrefix(line, fmt.Sprintf("%-24s %-8s", o.Name, o.Role))
		} else {
			line = "  " + line
		}
		b.WriteString(line + "\n")
	}
}
