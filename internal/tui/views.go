package tui

import (
	"context"
	"errors"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// action is what a key does on a view row. Arguments may hold {project},
// {app} and {row} (the first column of the selected row).
type action struct {
	key, label string
	args       []string
	confirm    bool // ask y/n first: it changes or deletes something
	edit       bool // put the command line into the editor to complete it
	console    bool // open a console in the sandbox of the row
	open       bool // open https://{row} in the browser
}

// Table is a view's data: a header and rows of cells. The first cell of a
// row is what its actions act on ({row}), the second is {row2}.
type Table struct {
	Header []string
	Rows   [][]string
}

// TableFunc loads a view's table from the API.
type TableFunc func(ctx context.Context, project client.Project, app string) (Table, error)

// viewDef is a tab that shows what a heroctl command prints, as a table.
type viewDef struct {
	name    string
	args    []string
	actions []action
}

var (
	projectFlag = []string{"--project", "{project}"}
	orgViews    = []viewDef{
		{name: "Ledger", args: []string{"balance", "ledger"}, actions: []action{
			{key: "t", label: "top up", args: []string{"balance", "topup"}, edit: true}}},
		{name: "Payments", args: []string{"balance", "payments"}},
		{name: "Members", args: []string{"members", "list"}, actions: []action{
			{key: "n", label: "invite", args: []string{"members", "invite"}, edit: true},
			{key: "e", label: "role", args: []string{"members", "set-role", "{row}"}, edit: true},
			{key: "d", label: "remove", args: []string{"members", "remove", "{row}"}, confirm: true}}},
		{name: "Invites", args: []string{"members", "invitations", "list"}, actions: []action{
			{key: "d", label: "revoke", args: []string{"members", "invitations", "revoke", "{row}"}, confirm: true}}},
		{name: "Teams", args: []string{"teams", "list"}, actions: []action{
			{key: "n", label: "new", args: []string{"teams", "create"}, edit: true},
			{key: "a", label: "add member", args: []string{"teams", "add", "{row}"}, edit: true},
			{key: "g", label: "grant project", args: []string{"teams", "grant", "{row}"}, edit: true},
			{key: "d", label: "delete", args: []string{"teams", "delete", "{row}"}, confirm: true}}},
		{name: "Tokens", args: []string{"tokens", "list"}, actions: []action{
			{key: "n", label: "new", args: []string{"tokens", "create"}, edit: true},
			{key: "d", label: "delete", args: []string{"tokens", "delete", "{row}"}, confirm: true}}},
		{name: "Approvals", args: []string{"approvals", "list"}, actions: []action{
			{key: "a", label: "approve", args: []string{"approvals", "approve", "{row}"}, confirm: true},
			{key: "x", label: "deny", args: []string{"approvals", "deny", "{row}"}, confirm: true}}},
		{name: "Audit", args: []string{"audit"}},
		{name: "Channels", args: []string{"notifications", "list"}, actions: []action{
			{key: "n", label: "new", args: []string{"notifications", "add"}, edit: true},
			{key: "t", label: "test", args: []string{"notifications", "test", "{row}"}},
			{key: "d", label: "delete", args: []string{"notifications", "delete", "{row}"}, confirm: true}}},
	}
	projectViews = []viewDef{
		{name: "Sandboxes", args: withProject("sandbox", "list"), actions: []action{
			{key: "n", label: "new", args: []string{"sandbox", "create", "NAME", "--project", "{project}"}, edit: true},
			{key: "c", label: "console", console: true},
			{key: "s", label: "start", args: withProject("sandbox", "start", "{row}")},
			{key: "x", label: "stop", args: withProject("sandbox", "stop", "{row}"), confirm: true},
			{key: "w", label: "reset", args: withProject("sandbox", "reset", "{row}", "--yes"), confirm: true},
			{key: "d", label: "delete", args: withProject("sandbox", "delete", "{row}", "--yes"), confirm: true}}},
		{name: "Secrets", args: withProject("secrets", "list"), actions: []action{
			{key: "n", label: "set", args: []string{"secrets", "set", "KEY", "--project", "{project}"}, edit: true},
			{key: "d", label: "delete", args: withProject("secrets", "delete", "{row}"), confirm: true}}},
		{name: "Volumes", args: withProject("volumes", "list"), actions: []action{
			{key: "n", label: "new", args: []string{"volumes", "create", "NAME", "--size", "1", "--project", "{project}"}, edit: true},
			{key: "u", label: "resize", args: []string{"volumes", "resize", "{row}", "--size", "", "--project", "{project}"}, edit: true},
			{key: "d", label: "destroy", args: withProject("volumes", "destroy", "{row}"), confirm: true}}},
		{name: "Snapshots", args: nil, actions: []action{
			{key: "n", label: "take", args: withProject("volumes", "snapshots", "create", "{row}"), confirm: true},
			{key: "t", label: "restore", args: withProject("volumes", "snapshots", "restore", "{row}", "{row2}"), confirm: true},
			{key: "d", label: "delete", args: withProject("volumes", "snapshots", "delete", "{row}", "{row2}"), confirm: true},
			{key: "e", label: "schedule", args: withProject("volumes", "snapshots", "schedule", "{row}"), edit: true}}},
		{name: "Domains", args: withProject("domains", "list"), actions: []action{
			{key: "v", label: "verify", args: withProject("domains", "verify", "{row}")},
			{key: "h", label: "challenge", args: withProject("domains", "challenge", "{row}")},
			{key: "o", label: "open", open: true}}},
		{name: "Databases", args: withProject("db", "list"), actions: []action{
			{key: "d", label: "destroy", args: withProject("db", "destroy", "{row}"), confirm: true}}},
		{name: "Jobs", args: withProject("jobs", "list"), actions: []action{
			{key: "g", label: "run now", args: withProject("jobs", "run", "{row}"), confirm: true},
			{key: "v", label: "runs", args: withProject("jobs", "runs", "{row}")},
			{key: "l", label: "logs", args: withProject("logs", "{row}")}}},
		{name: "Network", args: withProject("network", "show"), actions: []action{
			{key: "n", label: "allow", args: []string{"network", "add", "HOST", "--project", "{project}"}, edit: true},
			{key: "d", label: "remove", args: []string{"network", "remove", "HOST", "--project", "{project}"}, edit: true}}},
	}
	appViews = []viewDef{
		{name: "Revisions", args: withProject("deployments", "revisions", "{app}"), actions: []action{
			{key: "b", label: "roll back", args: withProject("deployments", "rollback", "{app}", "{row}"), confirm: true}}},
		{name: "Env", args: withProject("deployments", "env", "list", "{app}"), actions: []action{
			{key: "n", label: "set", args: []string{"deployments", "env", "set", "{app}", "KEY=VALUE", "--project", "{project}"}, edit: true},
			{key: "d", label: "unset", args: withProject("deployments", "env", "unset", "{app}", "{row}"), confirm: true}}},
		{name: "Alerts", args: withProject("deployments", "alerts", "list", "{app}"), actions: []action{
			{key: "n", label: "new", args: []string{"deployments", "alerts", "set", "{app}", "--metric", "cpu_percent", "--threshold", "80", "--project", "{project}"}, edit: true},
			{key: "d", label: "delete", args: withProject("deployments", "alerts", "delete", "{app}", "{row}"), confirm: true}}},
		{name: "Runs", args: withProject("jobs", "runs", "{app}"), actions: []action{
			{key: "g", label: "run now", args: withProject("jobs", "run", "{app}"), confirm: true}}},
		{name: filesView, args: withProject("volumes", "ls", "{dir}"), actions: []action{
			{key: "g", label: "download", args: []string{"volumes", "cp", "{file}", ".", "--project", "{project}"}, edit: true},
			{key: "u", label: "upload", args: []string{"volumes", "cp", "LOCAL_FILE", "{dest}", "--project", "{project}"}, edit: true},
			{key: "d", label: "delete", args: withProject("volumes", "rm", "{file}", "-r"), confirm: true}}},
		{name: "Staged", args: withProject("deployments", "staged", "{app}"), actions: []action{
			{key: "p", label: "promote", args: withProject("deployments", "promote", "{app}"), confirm: true},
			{key: "w", label: "discard", args: withProject("deployments", "discard", "{app}"), confirm: true}}},
	}
)

func withProject(args ...string) []string { return append(args, projectFlag...) }

// Native tabs come before the command views on each screen.
var nativeTabs = map[screen][]string{
	screenProjects: {"Projects", "All apps"},
	screenApps:     {"Apps"},
	screenApp:      {"Logs", "Events", "Metrics"},
}

func (m Model) views() []viewDef {
	switch m.screen {
	case screenProjects:
		return orgViews
	case screenApps:
		return projectViews
	}
	return appViews
}

func (m Model) tabNames() []string {
	names := append([]string{}, nativeTabs[m.screen]...)
	for _, v := range m.views() {
		names = append(names, v.name)
	}
	return names
}

// currentView is the command view of the open tab, if it is one.
func (m Model) currentView() (viewDef, bool) {
	i := m.tab - len(nativeTabs[m.screen])
	if vs := m.views(); i >= 0 && i < len(vs) {
		return vs[i], true
	}
	return viewDef{}, false
}

// viewState is what a command view printed.
type viewState struct {
	name   string
	header string
	rows   []viewRow // selectable rows, when the output is a table
	text   []string  // output that is not a table
	cursor int
	err    error
}

// viewRow is a row as shown and the values its actions use.
type viewRow struct {
	text, key, key2 string
}

type viewMsg struct {
	name  string
	out   string
	table *Table
	err   error
}

func (m Model) expand(args []string) ([]string, error) {
	row, row2 := m.rowKey(), m.rowKey2()
	out := make([]string, 0, len(args))
	for _, a := range args {
		if (strings.Contains(a, "{row}") && row == "") || (strings.Contains(a, "{row2}") && row2 == "") {
			return nil, errors.New("select a row first")
		}
		if strings.Contains(a, "{file}") && row == "" {
			return nil, errors.New("select a row first")
		}
		a = strings.NewReplacer("{dir}", m.remoteDir(), "{dest}", m.remoteDest(), "{file}", m.remoteFile(row), "{project}", m.project.Name, "{app}", m.app.AppName, "{row2}", row2, "{row}", row).Replace(a)
		out = append(out, a)
	}
	return out, nil
}

func (m Model) loadView() tea.Cmd {
	v, ok := m.currentView()
	if !ok {
		return nil
	}
	if f := m.opt.Tables[v.name]; f != nil {
		p, app := m.project, m.app.AppName
		return func() tea.Msg {
			t, err := f(context.Background(), p, app)
			return viewMsg{name: v.name, table: &t, err: err}
		}
	}
	if m.opt.Capture == nil || v.args == nil {
		return nil
	}
	args, _ := m.expand(v.args) // list commands hold no {row}
	return func() tea.Msg {
		out, err := m.opt.Capture(args)
		return viewMsg{name: v.name, out: out, err: err}
	}
}

// parseView turns command output into a table when its first line is a
// header (upper-case first word), else keeps it as text.
func parseView(name, out string, err error) viewState {
	vs := viewState{name: name, err: err}
	var lines []string
	for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if strings.TrimSpace(l) == "" || strings.HasPrefix(strings.TrimSpace(l), "---") {
			continue
		}
		lines = append(lines, strings.TrimRight(l, " "))
	}
	if err == nil && len(lines) > 0 && isHeader(lines[0]) {
		vs.header = lines[0]
		for _, l := range lines[1:] {
			k := textKey(l)
			vs.rows = append(vs.rows, viewRow{text: l, key: k})
		}
		return vs
	}
	vs.text = lines
	return vs
}

func isHeader(l string) bool {
	f := strings.Fields(l)
	if len(f) < 2 {
		return false
	}
	for _, r := range f[0] {
		if !unicode.IsUpper(r) && r != '(' && r != ')' {
			return false
		}
	}
	return true
}

func (m Model) visibleRows() []viewRow {
	var out []viewRow
	for _, r := range m.vw.rows {
		if m.match(r.text) {
			out = append(out, r)
		}
	}
	return out
}

// textKey is the first column of a printed row: a name or id. A "*" that
// marks the current entry is skipped and KEY=VALUE gives KEY.
func textKey(l string) string {
	for _, f := range strings.Fields(l) {
		if f == "*" {
			continue
		}
		if k, _, ok := strings.Cut(f, "="); ok {
			return k
		}
		return f
	}
	return ""
}

func (m Model) selectedRow() (viewRow, bool) {
	if _, ok := m.currentView(); !ok {
		return viewRow{}, false
	}
	rows := m.visibleRows()
	if len(rows) == 0 {
		return viewRow{}, false
	}
	return rows[clamp(m.vw.cursor, len(rows))], true
}

// rowKey is what the selected row's actions act on.
func (m Model) rowKey() string {
	r, _ := m.selectedRow()
	return r.key
}

func (m Model) rowKey2() string {
	r, _ := m.selectedRow()
	return r.key2
}

// tableView lays a table out in aligned columns.
func tableView(name string, t Table) viewState {
	widths := make([]int, len(t.Header))
	for i, h := range t.Header {
		widths[i] = len([]rune(h))
	}
	for _, r := range t.Rows {
		for i, c := range r {
			if i < len(widths) && len([]rune(c)) > widths[i] {
				widths[i] = len([]rune(c))
			}
		}
	}
	line := func(cells []string) string {
		var b strings.Builder
		for i, c := range cells {
			if i == len(cells)-1 {
				b.WriteString(c)
				break
			}
			b.WriteString(c + strings.Repeat(" ", widths[i]-len([]rune(c))+2))
		}
		return strings.TrimRight(b.String(), " ")
	}
	vs := viewState{name: name, header: line(t.Header)}
	for _, r := range t.Rows {
		row := viewRow{text: line(r)}
		if len(r) > 0 {
			row.key = r[0]
		}
		if len(r) > 1 {
			row.key2 = r[1]
		}
		vs.rows = append(vs.rows, row)
	}
	if len(t.Rows) == 0 {
		vs.header, vs.text = "", []string{"Nothing here."}
	}
	return vs
}
