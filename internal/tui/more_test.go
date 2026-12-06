package tui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func tables() map[string]TableFunc {
	return map[string]TableFunc{
		"Snapshots": func(_ context.Context, p client.Project, _ string) (Table, error) {
			return Table{Header: []string{"VOLUME", "SNAPSHOT", "SIZE"}, Rows: [][]string{
				{"data", "auto-1", "1 GiB"}, {"data", "manual-2", "2 GiB"}}}, nil
		},
		"Domains": func(_ context.Context, p client.Project, _ string) (Table, error) {
			return Table{Header: []string{"DOMAIN", "APP"}, Rows: [][]string{{"www.example.org", "web"}}}, nil
		},
		"Secrets": func(context.Context, client.Project, string) (Table, error) {
			return Table{Header: []string{"KEY"}}, nil
		},
		"Volumes": func(context.Context, client.Project, string) (Table, error) {
			return Table{}, errors.New("volumes down")
		},
	}
}

func TestTablesFromTheAPI(t *testing.T) {
	c := newCapturer()
	opt := c.opts()
	opt.Tables = tables()
	var opened string
	opt.Open = func(u string) error { opened = u; return nil }
	m := start(newFake(), opt)
	m = press(m, "enter", "5") // Snapshots
	has(t, m, "VOLUME  SNAPSHOT  SIZE", "data    auto-1    1 GiB", "t restore")
	m = press(m, "down", "t")
	has(t, m, "Run heroctl volumes snapshots restore data manual-2 --project shop? (y/n)")
	m = press(m, "n", "6") // Domains
	m = press(m, "o")
	if opened != "https://www.example.org" {
		t.Fatalf("opened %q", opened)
	}
	m.opt.Open = func(string) error { return errors.New("no browser") }
	m = press(m, "o")
	has(t, m, "no browser")
	m = press(m, "3") // Secrets: no rows
	has(t, m, "Nothing here.")
	m = press(m, "o", "4") // Volumes: error
	has(t, m, "volumes down")
	if len(c.got) != 0 {
		t.Fatalf("captured although tables exist: %v", c.got)
	}
	vs := tableView("x", Table{Header: []string{"A", "B"}, Rows: [][]string{{"long-value", "z", "extra"}}})
	if vs.header != "A           B" || vs.rows[0].key2 != "z" {
		t.Fatalf("layout %q %+v", vs.header, vs.rows)
	}
}

func TestMetricRangeSearchReplica(t *testing.T) {
	f := newFake()
	f.logs = []client.LogLine{{Alloc: "aaaaaaaa11", Text: "from a"}, {Alloc: "bbbbbbbb22", Text: "from b"}}
	m := start(f, Options{})
	m = press(m, "enter", "enter")
	has(t, m, "aaaaaaaa from a", "bbbbbbbb from b", "m range (1h)")
	m = press(m, "p")
	has(t, m, "Replica aaaaaaaa", "replica aaaaaaaa")
	if strings.Contains(m.View(), "from b") {
		t.Fatal("replica filter shows the other replica")
	}
	m = press(m, "p", "p")
	if m.replica != "" {
		t.Fatalf("replica cycles to %q", m.replica)
	}
	m.replica = "gone"
	if m.nextReplica() != "" {
		t.Fatal("unknown replica")
	}
	m.replica = ""
	m = press(m, "m")
	if m.metricRange != "6h" || m.tab != tabMetrics {
		t.Fatalf("range %q tab %d", m.metricRange, m.tab)
	}
	m.metricRange = "bogus"
	if m.nextRange() != "1h" {
		t.Fatal("unknown range")
	}
	m.metricRange = "1h"

	f.logs = []client.LogLine{{Text: "match 1"}}
	m = press(m, "1", "S", "e", "r", "r", "x", "bs")
	has(t, m, "search the last 7 days: err")
	m = press(m, "enter")
	has(t, m, "match 1", `search "err" in the last 7 days`)
	f.logs = []client.LogLine{{Text: "fresh"}}
	m = drain(m, appMsg{status: f.status, logs: f.logs})
	if strings.Contains(m.View(), "fresh") {
		t.Fatal("reload replaced the search results")
	}
	m = press(m, "esc")
	has(t, m, "fresh")
	if m.screen != screenApp {
		t.Fatal("esc left the app instead of clearing the search")
	}
	m = press(m, "S", "esc", "S", "enter")
	if m.searching || m.logSearch != "" {
		t.Fatal("empty search")
	}
	f.extraErr = errors.New("history down")
	m = press(m, "S", "x", "enter")
	has(t, m, "search logs: history down")
}

func TestActivityAndHistory(t *testing.T) {
	c := newCapturer()
	var saved []string
	opt := c.opts()
	opt.History = []string{"balance"}
	opt.SaveHistory = func(h []string) { saved = append([]string{}, h...) }
	m := start(newFake(), opt)
	m = press(m, "H")
	has(t, m, "Nothing run yet.")
	m = press(m, "x", "!")
	for _, r := range "version" {
		m = press(m, string(r))
	}
	next, cmd := m.Update(key("enter"))
	m = next.(Model)
	if cmd == nil || strings.Join(saved, "|") != "balance|version" {
		t.Fatalf("history %v", saved)
	}
	m = press(m, "H")
	has(t, m, "heroctl version", "running")
	m = press(m, "x")
	m = drain(m, commandDoneMsg{err: errors.New("exit 3")})
	m = press(m, "!")
	for _, r := range "version" {
		m = press(m, string(r))
	}
	m, _ = func() (Model, tea.Cmd) { n, c := m.Update(key("enter")); return n.(Model), c }()
	m = drain(m, commandDoneMsg{})
	m = press(m, "H")
	has(t, m, "exit 3", "ok")
	if len(saved) != 2 {
		t.Fatalf("a repeated line was saved twice: %v", saved)
	}
	m = press(m, "x")
	for i := range maxActivity + 5 {
		m = m.record([]string{"x", string(rune('a' + i%26))})
	}
	if len(m.activity) != maxActivity {
		t.Fatalf("activity %d", len(m.activity))
	}
	m = m.finish(nil)
	m = m.finish(errors.New("late")) // already finished
	if m.activity[len(m.activity)-1].err != nil {
		t.Fatal("finished twice")
	}
	m.history = nil
	for i := range maxHistory + 3 {
		m = m.remember(strings.Repeat("a", i+1))
	}
	if len(m.history) != maxHistory {
		t.Fatalf("history %d", len(m.history))
	}
	if m.remember("  ").history[len(m.history)-1] == "" {
		t.Fatal("blank line remembered")
	}
}

func TestEditor(t *testing.T) {
	m := start(newFake(), Options{})
	m.history = []string{"one", "two"}
	m.pal = editLine("secrets set KEY --project shop NAME")
	if m.pal.renderLine() == "" || m.pal.selFrom != 12 || m.pal.selTo != 15 {
		t.Fatalf("placeholder %d-%d", m.pal.selFrom, m.pal.selTo)
	}
	m = press(m, "D", "B")
	if m.pal.line != "secrets set DB --project shop NAME" {
		t.Fatalf("typed %q", m.pal.line)
	}
	m = press(m, "tab")
	if m.pal.line[m.pal.selFrom:m.pal.selTo] != "NAME" {
		t.Fatalf("tab selects %q", m.pal.line[m.pal.selFrom:m.pal.selTo])
	}
	m = press(m, "bs")
	if !strings.HasSuffix(m.pal.line, "shop ") {
		t.Fatalf("backspace on selection %q", m.pal.line)
	}
	for _, k := range []string{"home", "right", "delete", "end", "left", "bs", "ctrl+w", "ctrl+e", "ctrl+a", "ctrl+b", "ctrl+f", "ctrl+d"} {
		m = drain(m, keyMsg(k))
	}
	m.pal.line, m.pal.pos = "abc", 1
	m.pal.selFrom, m.pal.selTo = 0, 0
	if !strings.Contains(m.pal.renderLine(), "b") {
		t.Fatal("render")
	}
	m.pal.pos = 3
	if m.pal.renderLine() == "abc" {
		t.Fatal("cursor at the end not drawn")
	}
	m.pal.selFrom, m.pal.selTo = 0, 1
	m.pal.deleteForward()
	if m.pal.line != "bc" {
		t.Fatalf("delete selection %q", m.pal.line)
	}
	m.pal.selFrom, m.pal.selTo = 0, 1
	if m.pal.renderLine() == "" {
		t.Fatal("selection render")
	}
	m.pal.moveTo(0)
	m.pal.deleteBack()
	m.pal.moveTo(99)
	m.pal.deleteForward()
	m = press(m, "up", "up", "up")
	if m.pal.line != "one" {
		t.Fatalf("history up %q", m.pal.line)
	}
	m = press(m, "down")
	if m.pal.line != "two" {
		t.Fatalf("history down %q", m.pal.line)
	}
	m = press(m, "down")
	if m.pal.line != "bc" || m.pal.hist != -1 {
		t.Fatalf("back to the draft %q", m.pal.line)
	}
	m = press(m, "down")
	m = drain(m, keyMsg("ctrl+u"))
	if m.pal.line != "" {
		t.Fatal("ctrl+u")
	}
	p := editLine("no placeholders here")
	if p.hasSel() {
		t.Fatal("selection without placeholder")
	}
	m = press(m, "esc")
	if m.pal.editing {
		t.Fatal("esc keeps editing")
	}
}

func keyMsg(s string) tea.KeyMsg {
	types := map[string]tea.KeyType{
		"home": tea.KeyHome, "end": tea.KeyEnd, "left": tea.KeyLeft, "right": tea.KeyRight,
		"delete": tea.KeyDelete, "bs": tea.KeyBackspace, "ctrl+w": tea.KeyCtrlW, "ctrl+e": tea.KeyCtrlE,
		"ctrl+a": tea.KeyCtrlA, "ctrl+b": tea.KeyCtrlB, "ctrl+f": tea.KeyCtrlF, "ctrl+d": tea.KeyCtrlD,
		"ctrl+u": tea.KeyCtrlU,
	}
	return tea.KeyMsg{Type: types[s]}
}

func TestTabClickFitAndRefresh(t *testing.T) {
	c := newCapturer()
	m := start(newFake(), c.opts())
	// "1 Projects" is 12 columns wide with padding, "2 All apps" starts at 12.
	m = drain(m, tea.MouseMsg{X: 13, Y: tabsLine, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	if m.tab != 1 {
		t.Fatalf("tab click: %d", m.tab)
	}
	m = drain(m, tea.MouseMsg{X: 999, Y: tabsLine, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	if m.tab != 1 || m.tabAt(999) != -1 {
		t.Fatal("click past the tabs")
	}
	m = drain(m, tea.WindowSizeMsg{Width: 20, Height: 30})
	for _, l := range strings.Split(m.View(), "\n") {
		if w := len([]rune(stripANSI(l))); w > 20 {
			t.Fatalf("line of %d columns: %q", w, l)
		}
	}
	m.width = 0
	if m.fit("abc") != "abc" || m.wrapHelp("x") == "" {
		t.Fatal("fit without width")
	}

	// Lists reload on every third tick; nothing reloads under the editor.
	m = press(m, "1", "5")
	n := len(c.got)
	for range 3 {
		next, cmd := m.Update(tickMsg{})
		m = next.(Model)
		for _, msg := range run(cmd) {
			m = drain(m, msg)
		}
	}
	if len(c.got) != n+1 {
		t.Fatalf("reloads %d", len(c.got)-n)
	}
	m.pal.open = true
	for range 3 {
		next, _ := m.Update(tickMsg{})
		m = next.(Model)
	}
	if len(c.got) != n+1 {
		t.Fatal("reloaded under the palette")
	}
}

func stripANSI(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		switch {
		case r == 0x1b:
			in = true
		case in && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'):
			in = false
		case !in:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// syncBuffer is a bytes.Buffer safe for the program's writer goroutine.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestEndToEnd runs the real program loop: keys go in as bytes like from a
// terminal, the screen comes out as text.
func TestEndToEnd(t *testing.T) {
	in, w := io.Pipe()
	out := &syncBuffer{}
	p := tea.NewProgram(New(newFake(), Options{Run: func([]string) *exec.Cmd { return exec.Command("true") }}),
		tea.WithInput(in), tea.WithOutput(out), tea.WithoutSignals())
	done := make(chan error, 1)
	go func() { _, err := p.Run(); done <- err }()

	wait := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !strings.Contains(out.String(), want) {
			if time.Now().After(deadline) {
				t.Fatalf("screen never showed %q:\n%s", want, out.String())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	send := func(s string) {
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	wait("shop")
	send("\x1b[B") // arrow down: blog
	send("\x1b[A") // arrow up: shop
	send("\r")
	wait("web.heroapp.run")
	send("\r")
	wait("listening on :8080")
	send("2")
	wait("Events")
	send("?")
	wait("any key closes")
	send("x")
	send("q")
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("q did not quit")
	}
	_ = w.Close()
}
