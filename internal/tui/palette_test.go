package tui

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

func TestPalette(t *testing.T) {
	var ran []string
	m := start(newFake(), Options{
		Commands: []Command{
			{Path: "balance", Short: "Show the balance"},
			{Path: "logs", Use: "logs <app>", Short: "Show logs", Project: true},
			{Path: "secrets list", Use: "list", Short: "List secrets", Project: true},
		},
		Run: func(args []string) *exec.Cmd { ran = args; return exec.Command("true") },
	})
	m = press(m, ":")
	has(t, m, "Commands", "balance", "secrets list")
	m = press(m, "x", "y", "z")
	has(t, m, "No command matches.")
	m = press(m, "bs", "bs", "bs", "bs", "s", "e", "c", "enter")
	has(t, m, "heroctl secrets list ")
	m = press(m, "esc", "esc")
	if m.pal.open {
		t.Fatal("esc keeps the palette")
	}
	// From an app the app and project are filled in.
	m = press(m, "enter", "enter", ":", "l", "o", "g", "enter")
	if m.pal.line != "logs web --project shop " {
		t.Fatalf("line = %q", m.pal.line)
	}
	m = press(m, "-", "-", "s", "i", "n", "c", "e", " ", "\"", "1", " ", "h", "\"", "bs", "\"")
	next, cmd := m.Update(key("enter"))
	m = next.(Model)
	if cmd == nil || strings.Join(ran, "|") != "logs|web|--project|shop|--since|1 h" {
		t.Fatalf("ran %q", ran)
	}
	m = drain(m, commandDoneMsg{err: errors.New("exit 2")})
	has(t, m, "command: exit 2")
	m = drain(m, commandDoneMsg{})
	if m.err != nil {
		t.Fatal(m.err)
	}
	m = press(m, ":")
	m = press(m, "up", "down", "down", "enter")
	m.pal.line = "'open"
	m = press(m, "enter")
	has(t, m, "unfinished quote")
	m.pal.line = "  "
	m = press(m, "enter")
	has(t, m, "nothing to run")
	m = press(m, "esc", "esc")
	m = press(m, ":", "enter")
	m.opt.Run = nil
	m = press(m, "enter")
	has(t, m, "nothing to run")
}

func TestPaletteScrolls(t *testing.T) {
	var cmds []Command
	for i := range 40 {
		cmds = append(cmds, Command{Path: fmt.Sprintf("cmd%02d", i)})
	}
	m := start(newFake(), Options{Commands: cmds})
	m = drain(m, tea.WindowSizeMsg{Width: 80, Height: 10})
	m = press(m, ":")
	for range 10 {
		m = press(m, "down")
	}
	has(t, m, "cmd10")
	if strings.Contains(m.View(), "cmd00") {
		t.Fatal("palette did not scroll")
	}
}

func TestSplitArgs(t *testing.T) {
	for in, want := range map[string]string{
		`a b  c`:           "a|b|c",
		`a "b c" 'd e'`:    "a|b c|d e",
		`a\ b "x\"y" 'z\'`: `a b|x"y|z\`,
		`""`:               "",
	} {
		got, err := splitArgs(in)
		if err != nil || strings.Join(got, "|") != want {
			t.Errorf("splitArgs(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := splitArgs(`a\`); err == nil {
		t.Error("trailing backslash accepted")
	}
}

func TestPrefill(t *testing.T) {
	m := start(newFake(), Options{})
	m.project = client.Project{Name: "shop"}
	cases := map[string]Command{
		"logs web --project shop ":       {Path: "logs", Use: "logs <app>", Project: true},
		"volumes ls web --project shop ": {Path: "volumes ls", Use: "ls <app>[:<path>] --project <project>", Project: true},
		"secrets set --project shop ":    {Path: "secrets set", Use: "set <name> <value>", Project: true},
		"projects get shop ":             {Path: "projects get", Use: "get <name>"},
		"projects members list shop ":    {Path: "projects members list", Use: "list <project-name>"},
		"teams grant ":                   {Path: "teams grant", Use: "grant <team> <project>"},
		"sandbox start --project shop ":  {Path: "sandbox start", Use: "start <name> --project <project>", Project: true},
		"exec web --project shop ":       {Path: "exec", Use: "exec <app> --project <project> -- <command>", Project: true},
		"balance ":                       {Path: "balance", Use: "balance"},
	}
	m.screen, m.app = screenApp, client.Deployment{AppName: "web"}
	for want, c := range cases {
		if got := m.prefill(c); got != want {
			t.Errorf("%s: %q, want %q", c.Path, got, want)
		}
	}
	m.app.Kind = "sandbox"
	if got := m.prefill(Command{Path: "sandbox start", Use: "start <name>"}); got != "sandbox start web " {
		t.Errorf("sandbox: %q", got)
	}
	// On the app list the selected row counts; on the projects nothing does.
	m.screen, m.cursor, m.apps = screenApps, 1, newFake().apps
	if got := m.prefill(Command{Path: "logs", Use: "logs <app>"}); got != "logs db " {
		t.Errorf("apps list: %q", got)
	}
	m.screen = screenProjects
	if got := m.prefill(Command{Path: "logs", Use: "logs <app>"}); got != "logs " {
		t.Errorf("projects: %q", got)
	}
	m.screen, m.apps = screenApps, nil
	if got := m.prefill(Command{Path: "logs", Use: "logs <app>"}); got != "logs " {
		t.Errorf("empty apps: %q", got)
	}
}

func TestHintAndFreeLine(t *testing.T) {
	var ran []string
	m := start(newFake(), Options{
		Commands: []Command{{Path: "jobs runs", Use: "runs <job>", Short: "Show runs", Required: []string{"mode", "size"}}},
		Run:      func(args []string) *exec.Cmd { ran = args; return exec.Command("true") },
	})
	m = press(m, ":", "enter")
	has(t, m, "usage: runs <job>", "required: --mode, --size", "Show runs", "enter run")
	m.pal.line = "unknown thing"
	if m.hint() != "" {
		t.Error("hint for an unknown command")
	}
	m = press(m, "esc", "esc", "!")
	if !m.pal.editing || m.pal.line != "" {
		t.Fatalf("! = %+v", m.pal)
	}
	m = press(m, "v", "e", "r", "s", "i", "o", "n")
	if _, cmd := m.Update(key("enter")); cmd == nil || strings.Join(ran, " ") != "version" {
		t.Fatalf("ran %q", ran)
	}
}

func TestLatestPerApp(t *testing.T) {
	got := latestPerApp([]client.Deployment{
		{AppName: "web", Image: "v1", CreatedAt: "2026-01-01T00:00:00Z"},
		{AppName: "db", Image: "d1", CreatedAt: "2026-01-01T00:00:00Z"},
		{AppName: "web", Image: "v3", CreatedAt: "2026-03-01T00:00:00Z"},
		{AppName: "web", Image: "v2", CreatedAt: "2026-02-01T00:00:00Z"},
	})
	if len(got) != 2 || got[0].Image != "v3" || got[1].Image != "d1" {
		t.Fatalf("got %+v", got)
	}
}
