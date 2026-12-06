package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

func TestAutoRefresh(t *testing.T) {
	f := newFake()
	m := start(f, Options{Refresh: time.Millisecond})
	if m2 := drain(m, tickMsg{}); m2.screen != screenProjects {
		t.Fatal("tick moved the screen")
	}
	m = press(m, "enter", "enter")
	f.logs = append(f.logs, client.LogLine{Text: "new line"})
	next, cmd := m.Update(tickMsg{})
	m = next.(Model)
	if cmd == nil {
		t.Fatal("no reload on tick")
	}
	for _, msg := range run(cmd) { // the batch: reload and next tick
		m = drain(m, msg)
	}
	has(t, m, "new line")
	m = press(m, "a")
	has(t, m, "Auto refresh off", "auto (off)")
	f.logs = append(f.logs, client.LogLine{Text: "later"})
	m = drain(m, tickMsg{})
	if strings.Contains(m.View(), "later") {
		t.Fatal("reloaded with auto refresh off")
	}
	m = press(m, "a")
	has(t, m, "Auto refresh on")
}

func TestHeaderFallbacks(t *testing.T) {
	f := newFake()
	spend := int64(3_000_000)
	f.spendable = &spend
	has(t, start(f, Options{}), "balance 3.00 EUR")
	f.balErr = errors.New("x")
	m := start(f, Options{})
	has(t, m, "acme")
	if strings.Contains(m.View(), "balance") {
		t.Error("balance shown after an error")
	}
	f.orgErr = errors.New("x")
	if m := start(f, Options{}); strings.Contains(m.View(), "acme") {
		t.Error("org shown after an error")
	}
}

func TestErrorsAreShown(t *testing.T) {
	f := newFake()
	f.err = errors.New("boom")
	m := start(f, Options{})
	has(t, m, "Error: boom")
	f.err = nil
	m = press(m, "r")
	if m.err != nil || len(m.projects) != 2 {
		t.Fatalf("reload did not recover: %v", m.err)
	}
	m = press(m, "enter")
	f.err = errors.New("apps down")
	m = press(m, "r")
	has(t, m, "apps down")
	f.err = nil
	m = press(m, "r", "enter")
	f.err = errors.New("status down")
	m = press(m, "r")
	has(t, m, "status down")
	m = press(m, "R", "y")
	has(t, m, "status down")
}

func TestEmptyLists(t *testing.T) {
	m := start(&fakeAPI{}, Options{})
	has(t, m, "No projects.")
	if m = press(m, "enter"); m.screen != screenProjects {
		t.Fatal("opened a missing project")
	}
	m.screen, m.loading = screenApps, false
	has(t, m, "No apps in this project.")
	if m = press(m, "enter"); m.screen != screenApps {
		t.Fatal("opened a missing app")
	}
	if !strings.Contains(statusText(""), "unknown") {
		t.Error("empty status")
	}
}

func TestLogScrollWindow(t *testing.T) {
	f := newFake()
	f.logs = nil
	for i := range 50 {
		f.logs = append(f.logs, client.LogLine{Text: fmt.Sprintf("line-%02d", i)})
	}
	m := start(f, Options{})
	m = drain(m, tea.WindowSizeMsg{Width: 80, Height: 10})
	m = press(m, "enter", "enter")
	s, e := m.window(len(f.logs))
	if e-s != 5 || f.logs[e-1].Text != "line-49" {
		t.Fatalf("window %d..%d", s, e)
	}
	m = press(m, "up", "k")
	has(t, m, "line-47", "2 newer lines below")
	m = press(m, "down", "j", "j")
	if m.scroll != 0 {
		t.Fatalf("scroll = %d", m.scroll)
	}
	m.scroll = 100
	if s, e := m.window(len(f.logs)); s != 0 || e != 1 {
		t.Fatalf("over-scrolled window %d..%d", s, e)
	}
	if s, e := m.window(0); s != 0 || e != 0 {
		t.Fatalf("empty window %d..%d", s, e)
	}
}

func TestQuitAndUnknown(t *testing.T) {
	m := start(newFake(), Options{})
	if _, cmd := m.Update(key("q")); cmd == nil {
		t.Fatal("q does not quit")
	}
	if _, cmd := m.Update(struct{}{}); cmd != nil {
		t.Fatal("unknown message produced a command")
	}
	m = press(m, "/", "x")
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyTab}); cmd != nil {
		t.Fatal("tab in filter mode")
	}
}

func TestHelpers(t *testing.T) {
	for _, s := range []string{"running", "failed", "pending", ""} {
		if statusText(s) == "" {
			t.Errorf("statusText(%q) is empty", s)
		}
	}
	for _, s := range []string{"ok", "denied", "other"} {
		if outcomeText(s) == "" {
			t.Errorf("outcomeText(%q) is empty", s)
		}
	}
	if clamp(5, 0) != 0 || clamp(-1, 3) != 0 || clamp(7, 3) != 2 {
		t.Error("clamp")
	}
	if indexOf(nil, "x") != 0 {
		t.Error("indexOf")
	}
	m := New(&fakeAPI{}, Options{})
	if m.opt.Format(1.5, "") != "1.50" || m.opt.Spark(nil, 3) != "" {
		t.Error("default formatters")
	}
}

func TestArrowsOnAppScreen(t *testing.T) {
	f := newFake()
	m := start(f, Options{})
	m = press(m, "enter", "enter", "right")
	if m.tab != tabEvents {
		t.Fatalf("right = tab %d", m.tab)
	}
	m = press(m, "down")
	has(t, m, "garbage")
	if strings.Contains(m.View(), "v2") {
		t.Fatal("down did not scroll the events")
	}
	m = press(m, "left", "left")
	if m.tab != len(m.tabNames())-1 || m.screen != screenApp {
		t.Fatalf("left = tab %d screen %d", m.tab, m.screen)
	}
}
