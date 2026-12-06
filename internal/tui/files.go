package tui

import (
	"path"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// filesView browses the volumes an app has mounted, one folder at a time.
const filesView = "Files"

// filesState is the folder the Files tab shows. It belongs to one app: on
// another app the browser starts again at the volume's top folder.
type filesState struct {
	app string
	dir string // relative to the volume's top folder, or absolute
}

func (m Model) filesDir() string {
	if m.files.app != m.app.AppName {
		return ""
	}
	return m.files.dir
}

// remoteDir is the shown folder as "app:path" for volumes ls.
func (m Model) remoteDir() string { return m.app.AppName + ":" + m.filesDir() }

// remoteDest is the shown folder as a copy destination.
func (m Model) remoteDest() string {
	if d := m.filesDir(); d != "" {
		return m.app.AppName + ":" + strings.TrimSuffix(d, "/") + "/"
	}
	return m.app.AppName + ":"
}

// remoteFile is a name in the shown folder as "app:path".
func (m Model) remoteFile(name string) string {
	return m.app.AppName + ":" + path.Join(m.filesDir(), name)
}

// fileRows makes the name (the last column, it may hold spaces) the key of
// each row of a volumes ls listing and its type the second key.
func fileRows(vs viewState) viewState {
	for i, r := range vs.rows {
		f := strings.Fields(r.text)
		if len(f) < 5 {
			continue
		}
		// TYPE SIZE DATE TIME NAME...
		idx := strings.Index(r.text, f[3]) + len(f[3])
		vs.rows[i].key = strings.TrimSpace(r.text[idx:])
		vs.rows[i].key2 = f[0]
	}
	return vs
}

// filesKey walks the folders: enter opens the selected one, backspace goes
// up.
func (m Model) filesKey(k tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	switch k.String() {
	case "enter":
		r, ok := m.selectedRow()
		if !ok || r.key2 != "dir" {
			return m, nil, true
		}
		m.files = filesState{app: m.app.AppName, dir: path.Join(m.filesDir(), r.key)}
	case "backspace":
		d := m.filesDir()
		if d == "" || d == "/" {
			return m, nil, true
		}
		up := path.Dir(d)
		if up == "." {
			up = ""
		}
		m.files = filesState{app: m.app.AppName, dir: up}
	default:
		return m, nil, false
	}
	m.vw.cursor, m.loading = 0, true
	m.notice = "Folder " + m.remoteDir()
	return m, m.loadView(), true
}
