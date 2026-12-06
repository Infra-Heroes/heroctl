package tui

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// Command is one heroctl command the palette offers.
type Command struct {
	Path  string // "deployments list"
	Use   string // "list", "logs <app>"
	Short string
	// Project says whether the command takes --project.
	Project bool
	// Required lists the flags the command cannot run without.
	Required []string
}

// palette is the state of the command palette.
type palette struct {
	open    bool
	editing bool
	filter  string
	cursor  int
	line    string
	// The editor: cursor, selected placeholder, history position and the
	// line being written before the history was opened.
	pos, selFrom, selTo int
	hist                int
	draft               string
}

type commandDoneMsg struct{ err error }

func (m Model) paletteCommands() []Command {
	var out []Command
	for _, c := range m.opt.Commands {
		if m.pal.filter == "" || strings.Contains(strings.ToLower(c.Path+" "+c.Short), strings.ToLower(m.pal.filter)) {
			out = append(out, c)
		}
	}
	return out
}

// current is the app the screen points at: the open one, or the selected row
// of the app list.
func (m Model) current() (client.Deployment, bool) {
	switch m.screen {
	case screenApp:
		return m.app, true
	case screenApps:
		if ds := m.visibleApps(); len(ds) > 0 {
			return ds[clamp(m.cursor, len(ds))], true
		}
	}
	return client.Deployment{}, false
}

// prefill turns a command into a command line with what the screen already
// knows. Positional arguments are filled from the left while the screen has
// a value for them (app, sandbox, project); the first it cannot fill stops it,
// so nothing lands in the wrong place. --project is added when the command
// takes it.
func (m Model) prefill(c Command) string {
	line := c.Path
	app, hasApp := m.current()
	words := strings.Fields(c.Use)
	for _, w := range words[min(1, len(words)):] {
		if !strings.HasPrefix(w, "<") {
			if strings.HasPrefix(w, "-") || strings.HasPrefix(w, "[") {
				break
			}
			continue
		}
		var v string
		switch {
		case strings.HasPrefix(w, "<app>") && hasApp:
			v = app.AppName
		case w == "<name>" && strings.HasPrefix(c.Path, "sandbox ") && hasApp && app.Kind == "sandbox":
			v = app.AppName
		case (w == "<project>" || w == "<project-name>" || (w == "<name>" && c.Path == "projects get")) && m.project.Name != "":
			v = m.project.Name
		}
		if v == "" {
			break
		}
		line += " " + v
	}
	if c.Project && m.project.Name != "" {
		line += " --project " + m.project.Name
	}
	return line + " "
}

// hint shows how the chosen command is used and the flags it needs.
func (m Model) hint() string {
	for _, c := range m.opt.Commands {
		if strings.HasPrefix(m.pal.line, c.Path+" ") || m.pal.line == c.Path {
			h := "usage: " + c.Use
			if len(c.Required) > 0 {
				h += "  ·  required: --" + strings.Join(c.Required, ", --")
			}
			if c.Short != "" {
				h += "\n" + c.Short
			}
			return h
		}
	}
	return ""
}

func (m Model) paletteKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := &m.pal
	if p.editing {
		next, run := m.editKey(k)
		if !run {
			return next, nil
		}
		m = next
		args, err := splitArgs(m.pal.line)
		if err != nil || len(args) == 0 || m.opt.Run == nil {
			if err == nil {
				err = errors.New("nothing to run")
			}
			m.err = err
			return m, nil
		}
		m = m.remember(m.pal.line)
		m.pal = palette{}
		m.notice, m.err = "", nil
		m = m.record(args)
		return m, tea.ExecProcess(m.opt.Run(args), func(err error) tea.Msg { return commandDoneMsg{err} })
	}
	cmds := m.paletteCommands()
	switch k.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.pal = palette{}
	case tea.KeyUp:
		p.cursor = clamp(p.cursor-1, len(cmds))
	case tea.KeyDown:
		p.cursor = clamp(p.cursor+1, len(cmds))
	case tea.KeyEnter, tea.KeyTab:
		if len(cmds) > 0 {
			filter := p.filter
			m.pal = editLine(m.prefill(cmds[p.cursor]))
			m.pal.filter = filter
		}
	case tea.KeyBackspace:
		if r := []rune(p.filter); len(r) > 0 {
			p.filter, p.cursor = string(r[:len(r)-1]), 0
		}
	case tea.KeyRunes, tea.KeySpace:
		p.filter, p.cursor = p.filter+string(k.Runes), 0
	}
	return m, nil
}

func (m Model) viewPalette(b *strings.Builder) {
	if m.pal.editing {
		b.WriteString(titleStyle.Render("Run") + dimStyle.Render("  type to replace the highlighted part · tab next part · ↑/↓ history") + "\n\n")
		b.WriteString(warnStyle.Render("heroctl ") + m.pal.renderLine() + "\n")
		if h := m.hint(); h != "" {
			b.WriteString("\n" + dimStyle.Render(h) + "\n")
		}
		return
	}
	b.WriteString(titleStyle.Render("Commands") + "  " + warnStyle.Render(":"+m.pal.filter+"█") + "\n\n")
	cmds := m.paletteCommands()
	if len(cmds) == 0 {
		b.WriteString(dimStyle.Render("No command matches.") + "\n")
		return
	}
	start := 0
	if m.pal.cursor >= m.room() {
		start = m.pal.cursor - m.room() + 1
	}
	for i := start; i < len(cmds) && i < start+m.room(); i++ {
		line := fmt.Sprintf("%-28s %s", cmds[i].Path, dimStyle.Render(cmds[i].Short))
		if i == m.pal.cursor {
			line = selStyle.Render("› "+fmt.Sprintf("%-28s", cmds[i].Path)) + " " + cmds[i].Short
		} else {
			line = "  " + line
		}
		b.WriteString(line + "\n")
	}
}

// splitArgs splits a command line like a shell would, with single and double
// quotes and backslash escapes, but runs nothing.
func splitArgs(s string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inArg, esc := false, false
	var quote rune
	for _, r := range s {
		switch {
		case esc:
			cur.WriteRune(r)
			esc = false
		case r == '\\' && quote != '\'':
			esc, inArg = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, inArg = r, true
		case unicode.IsSpace(r):
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
		default:
			cur.WriteRune(r)
			inArg = true
		}
	}
	if quote != 0 || esc {
		return nil, errors.New("unfinished quote")
	}
	if inArg {
		args = append(args, cur.String())
	}
	return args, nil
}
