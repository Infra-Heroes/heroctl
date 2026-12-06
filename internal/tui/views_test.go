package tui

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// capturer answers command views with canned output and records runs.
type capturer struct {
	out  map[string]string
	errs map[string]error
	ran  []string
	got  []string
}

func (c *capturer) capture(args []string) (string, error) {
	k := strings.Join(args, " ")
	c.got = append(c.got, k)
	return c.out[k], c.errs[k]
}

func (c *capturer) opts() Options {
	return Options{
		Capture: c.capture,
		Run: func(args []string) *exec.Cmd {
			c.ran = append(c.ran, strings.Join(args, " "))
			return exec.Command("true")
		},
		Console: func(p, a, k string) *exec.Cmd {
			c.ran = append(c.ran, "console "+p+"/"+a+"/"+k)
			return exec.Command("true")
		},
	}
}

func newCapturer() *capturer {
	return &capturer{out: map[string]string{
		"secrets list --project shop":              "KEY       UPDATED\nDB_URL    today\nAPI_KEY   today\n",
		"members list":                             "PRINCIPAL ID   EMAIL   ROLE\n--------------------------\n42   a@b.c   owner\n",
		"deployments revisions web --project shop": "   REVISION  IMAGE\n*  aaa111    web:2\n   bbb222    web:1\n",
		"deployments env list web --project shop":  "A=1\nB=2\n",
		"approvals list":                           "Nothing waits for approval.\n",
	}, errs: map[string]error{}}
}

// run feeds the command a key returned through the model, so ExecProcess
// commands count as run.
func runKey(t *testing.T, m Model, k string) (Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(key(k))
	return next.(Model), cmd
}

func TestProjectViewsListAndAct(t *testing.T) {
	c := newCapturer()
	m := start(newFake(), c.opts())
	m = press(m, "enter") // shop
	if got := m.tabNames(); strings.Join(got, ",") != "Apps,Sandboxes,Secrets,Volumes,Snapshots,Domains,Databases,Jobs,Network" {
		t.Fatalf("tabs %v", got)
	}
	m = press(m, "3") // Secrets
	has(t, m, "KEY", "DB_URL", "API_KEY", "n set · d delete")
	m = press(m, "down")
	if m.rowKey() != "API_KEY" {
		t.Fatalf("row %q", m.rowKey())
	}
	m = press(m, "d")
	has(t, m, "Run heroctl secrets delete API_KEY --project shop? (y/n)")
	m, cmd := runKey(t, m, "y")
	if cmd == nil || fmt.Sprint(c.ran) != "[secrets delete API_KEY --project shop]" {
		t.Fatalf("ran %v", c.ran)
	}
	m = drain(m, commandDoneMsg{})
	if c.got[len(c.got)-1] != "secrets list --project shop" {
		t.Fatalf("not reloaded: %v", c.got)
	}
	m = press(m, "n")
	if !m.pal.editing || m.pal.line != "secrets set KEY --project shop " {
		t.Fatalf("edit %q", m.pal.line)
	}
	m = press(m, "esc", "esc")
	m = press(m, "/", "d", "b", "enter")
	if rows := m.visibleRows(); len(rows) != 1 || m.rowKey() != "DB_URL" {
		t.Fatalf("filtered %v", rows)
	}
	m = press(m, "esc", "esc")
	if m.tab != 0 || m.screen != screenApps {
		t.Fatalf("esc from a view: tab %d screen %d", m.tab, m.screen)
	}
}

func TestViewRowKeys(t *testing.T) {
	c := newCapturer()
	m := start(newFake(), c.opts())
	m = press(m, "enter", "enter", "4") // web, Revisions
	if m.rowKey() != "aaa111" {
		t.Fatalf("revision row %q", m.rowKey())
	}
	m = press(m, "down", "b")
	has(t, m, "rollback web bbb222 --project shop")
	m = press(m, "n", "5") // cancel, Env
	if len(m.vw.rows) != 0 || len(m.vw.text) != 2 {
		t.Fatalf("env is no table: %+v", m.vw)
	}
	m.vw = parseView("Env", "KEY  VALUE\nA=1  y\n", nil)
	if m.rowKey() != "A" {
		t.Fatalf("env key %q", m.rowKey())
	}
}

func TestOrgViewsAndText(t *testing.T) {
	c := newCapturer()
	m := start(newFake(), c.opts())
	m = press(m, "tab", "tab", "tab", "tab") // Members
	if v, _ := m.currentView(); v.name != "Members" {
		t.Fatalf("view %q", v.name)
	}
	has(t, m, "PRINCIPAL ID", "42", "a@b.c", "e role")
	if strings.Contains(m.View(), "-----") {
		t.Error("separator line shown")
	}
	m = press(m, "e")
	if m.pal.line != "members set-role 42 " {
		t.Fatalf("edit %q", m.pal.line)
	}
	m = press(m, "esc", "esc", "9") // Approvals: plain text
	has(t, m, "Nothing waits for approval.")
	m = press(m, "a")
	has(t, m, "select a row first")
	c.errs["audit"] = errors.New("exit status 1")
	c.out["audit"] = "Error: forbidden\n"
	m = press(m, "tab") // Audit
	has(t, m, "Error: forbidden")
	delete(c.out, "audit")
	m = press(m, "r")
	has(t, m, "exit status 1")
	m = press(m, "8") // Tokens: empty output
	has(t, m, "Nothing here.")
}

func TestSandboxActions(t *testing.T) {
	c := newCapturer()
	c.out["sandbox list --project shop"] = "NAME  STATUS\nbox1  running\n"
	m := start(newFake(), c.opts())
	m = press(m, "enter", "2")
	m, cmd := runKey(t, m, "c")
	if cmd == nil || c.ran[0] != "console shop/box1/sandbox" {
		t.Fatalf("console %v", c.ran)
	}
	m, cmd = runKey(t, m, "s")
	if cmd == nil || c.ran[1] != "sandbox start box1 --project shop" {
		t.Fatalf("start %v", c.ran)
	}
	m = press(m, "w")
	has(t, m, "sandbox reset box1 --yes --project shop")
	m = press(m, "n")
	c.out["sandbox list --project shop"] = "No sandboxes.\n"
	m = press(m, "r", "c")
	has(t, m, "select a row first")
	m.opt.Console = nil
	m = press(m, "c")
	has(t, m, "select a row first")
}

func TestScreenKeys(t *testing.T) {
	c := newCapturer()
	m := start(newFake(), c.opts())
	m = press(m, "n")
	if m.pal.line != "projects create " {
		t.Fatalf("new project %q", m.pal.line)
	}
	m = press(m, "esc", "esc", "D")
	has(t, m, "Run heroctl projects delete shop? (y/n)")
	m = press(m, "n", "enter", "+")
	has(t, m, "Run heroctl deploy --project shop? (y/n)")
	m = press(m, "n", "n")
	if !strings.HasPrefix(m.pal.line, "sandbox create NAME --project shop") {
		t.Fatalf("new sandbox %q", m.pal.line)
	}
	m = press(m, "esc", "esc", "enter")
	for k, want := range map[string]string{
		"s": "deployments start web --project shop",
		"x": "deployments stop web --project shop",
		"D": "deployments delete web --project shop",
	} {
		m = press(m, k)
		has(t, m, "Run heroctl "+want+"? (y/n)")
		m = press(m, "n")
	}
	m = press(m, "u")
	if m.pal.line != "deployments update web --project shop --cpu 1 --memory 512 " {
		t.Fatalf("scale %q", m.pal.line)
	}
	// Keys of another tab do nothing on a list tab.
	m = press(m, "esc", "esc", "esc", "2", "+", "esc", "esc", "2", "n", "D")
	if m.confirm != "" {
		t.Fatalf("confirm on a view: %q", m.confirm)
	}
	m.opt.Run = nil
	m.confirm, m.pending = "run", []string{"x"}
	if _, cmd := m.Update(key("y")); cmd != nil {
		t.Fatal("ran without a runner")
	}
}

func TestAllApps(t *testing.T) {
	f := newFake()
	m := start(newFake(), Options{})
	m.api = f
	m = press(m, "2")
	has(t, m, "PROJECT", "shop", "blog", "web.heroapp.run", "sandbox")
	if n := len(m.visibleAll()); n != 4 {
		t.Fatalf("rows %d", n)
	}
	m = press(m, "/", "b", "l", "o", "g", "enter")
	if n := len(m.visibleAll()); n != 2 {
		t.Fatalf("filtered rows %d", n)
	}
	m = press(m, "esc", "down", "enter")
	if m.screen != screenApp || m.app.AppName != "db" || m.project.Name != "shop" {
		t.Fatalf("opened %s/%s", m.project.Name, m.app.AppName)
	}
	m = press(m, "esc", "esc")
	f.err = errors.New("down")
	m = press(m, "2")
	has(t, m, "shop: down")
	f.err = nil
	m.all = nil
	m.loading = false
	has(t, m, "No apps.")
	if next, _ := m.openFromAll(); next.(Model).screen != screenProjects {
		t.Fatal("opened from an empty list")
	}
}

func TestFollowLogs(t *testing.T) {
	f := newFake()
	f.stream = "one\ntwo\n"
	m := start(f, Options{})
	m = press(m, "enter", "enter", "3", "f")
	if m.tab != tabLogs {
		t.Fatalf("follow left tab %d", m.tab)
	}
	has(t, m, "one", "two", "Live logs ended")
	if m.follow != nil {
		t.Fatal("still following after the end")
	}

	f.streamErr = errors.New("no stream")
	m = press(m, "f")
	has(t, m, "live logs: no stream")

	// A running stream keeps the logs on reload and stops with f.
	f.streamErr = nil
	fl := &follower{cancel: func() {}, lines: make(chan string)}
	m.follow = fl
	m = drain(m, appMsg{status: f.status, logs: nil})
	if len(m.logs) == 0 {
		t.Fatal("reload replaced the live logs")
	}
	m.scroll = 1
	next, cmd := m.Update(logLineMsg{f: fl, text: "three"})
	m = next.(Model)
	if cmd == nil || m.logs[len(m.logs)-1].Text != "three" || m.scroll != 2 {
		t.Fatalf("line not added: scroll %d", m.scroll)
	}
	if next, cmd := m.Update(logLineMsg{f: &follower{}, text: "old"}); cmd != nil || len(next.(Model).logs) != len(m.logs) {
		t.Fatal("a stopped stream added a line")
	}
	if next, _ := m.Update(followEndMsg{f: &follower{}}); next.(Model).follow == nil {
		t.Fatal("an old stream ended the new one")
	}
	m = press(m, "f")
	if m.follow != nil {
		t.Fatal("f did not stop")
	}
	has(t, m, "Live logs stopped")
	m.logs = make([]client.LogLine, maxLogs)
	m.follow = fl
	next, _ = m.Update(logLineMsg{f: fl, text: "x"})
	if len(next.(Model).logs) != maxLogs {
		t.Fatal("logs grow without bound")
	}
	if _, cmd := m.Update(key("q")); cmd == nil {
		t.Fatal("q")
	}
}

func TestMouse(t *testing.T) {
	c := newCapturer()
	m := start(newFake(), c.opts())
	click := func(m Model, y int) Model {
		return drain(m, tea.MouseMsg{X: 3, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	}
	m = drain(m, tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	if m.cursor != 1 {
		t.Fatalf("wheel down: %d", m.cursor)
	}
	m = drain(m, tea.MouseMsg{Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	m = click(m, bodyTop+1)
	if m.cursor != 1 || m.screen != screenProjects {
		t.Fatalf("click selects: %d", m.cursor)
	}
	m = click(m, bodyTop+1)
	if m.screen != screenApps || m.project.Name != "blog" {
		t.Fatal("second click does not open")
	}
	m = press(m, "esc", "esc")
	m = drain(m, tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	m = click(m, 0)
	m = press(m, "2")
	m = click(m, bodyTop+2)
	if m.cursor != 1 {
		t.Fatalf("overview click: %d", m.cursor)
	}
	m = press(m, "5") // Members, one row under the header
	m = click(m, bodyTop+1)
	if m.vw.cursor != 0 {
		t.Fatalf("view click: %d", m.vw.cursor)
	}
	m = click(m, bodyTop+1)
	m = click(m, bodyTop+30)
	m.pal.open = true
	if next, _ := m.mouse(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress}); next.(Model).vw.cursor != 0 {
		t.Fatal("mouse acts under the palette")
	}
}

func TestCopy(t *testing.T) {
	var copied []string
	c := newCapturer()
	opt := c.opts()
	opt.Copy = func(s string) error {
		if s == "fail" {
			return errors.New("no clipboard")
		}
		copied = append(copied, s)
		return nil
	}
	m := start(newFake(), opt)
	m = press(m, "y", "2", "y", "1", "enter", "y", "enter", "y", "4", "y")
	if got := strings.Join(copied, ","); got != "shop,web,web,https://web.heroapp.run,aaa111" {
		t.Fatalf("copied %s", got)
	}
	m = press(m, "esc", "esc")
	m.screen, m.app = screenApp, client.Deployment{AppName: "plain"}
	if m.copyValue() != "plain" {
		t.Fatal("app without address")
	}
	m.screen, m.tab, m.all = screenProjects, 1, nil
	if m.copyValue() != "" {
		t.Fatal("empty overview")
	}
	m.screen, m.tab, m.projects = screenApps, 0, nil
	m.apps = nil
	if m.copyValue() != "" {
		t.Fatal("empty apps")
	}
	m = m.copy()
	if m.err == nil {
		t.Fatal("empty copy accepted")
	}
	m.opt.Copy = func(string) error { return errors.New("no clipboard") }
	m.screen = screenProjects
	m.tab, m.projects = 0, []client.Project{{Name: "p"}}
	if m = m.copy(); m.err == nil || !strings.Contains(m.err.Error(), "no clipboard") {
		t.Fatalf("err %v", m.err)
	}
}

func TestHelpLines(t *testing.T) {
	m := start(newFake(), Options{})
	if !strings.Contains(m.help(), "n new project") {
		t.Error(m.help())
	}
	m = press(m, "2")
	if !strings.HasPrefix(m.help(), "enter open\n") {
		t.Error(m.help())
	}
	m = press(m, "1", "enter")
	if !strings.Contains(m.help(), "+ deploy here") {
		t.Error(m.help())
	}
	m = press(m, "enter")
	m.follow = &follower{cancel: func() {}}
	if !strings.Contains(m.help(), "f stop live") {
		t.Error(m.help())
	}
	m.auto = false
	if !strings.Contains(m.help(), "auto (off)") {
		t.Error(m.help())
	}
	if isHeader("x") || isHeader("lower case") || !isHeader("CHANGE (EUR)  X") {
		t.Error("isHeader")
	}
}
