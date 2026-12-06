package tui

import (
	"errors"
	"fmt"
	"os/exec"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func TestConsoleAsksToAllowAccess(t *testing.T) {
	f := newFake()
	var kinds []string
	opt := Options{Console: func(_, app, kind string) *exec.Cmd {
		kinds = append(kinds, app+"/"+kind)
		return exec.Command("true")
	}}
	m := start(f, opt)
	m = press(m, "enter", "down", "enter") // db: a sandbox, no question
	if _, cmd := m.Update(key("c")); cmd == nil || fmt.Sprint(kinds) != "[db/sandbox]" {
		t.Fatalf("sandbox console: %v", kinds)
	}
	f.apps[0].ExecEnabled = false
	m = start(f, opt)
	m = press(m, "enter", "enter", "c")
	has(t, m, "Console access is off for web. Turn it on and open a console? (y/n)")
	m = press(m, "n")
	if len(f.execSet) != 0 {
		t.Fatal("access changed without yes")
	}
	m = press(m, "c")
	next, cmd := m.Update(key("y"))
	m = next.(Model)
	msg := cmd()
	if _, ok := msg.(execOnMsg); !ok || fmt.Sprint(f.execSet) != "[p1/web=true]" {
		t.Fatalf("msg %T, set %v", msg, f.execSet)
	}
	next, cmd = m.Update(msg)
	m = next.(Model)
	if cmd == nil || !m.app.ExecEnabled || len(kinds) != 2 {
		t.Fatalf("console not opened after allowing: %v", kinds)
	}
	f.execErr = errors.New("forbidden")
	m.app.ExecEnabled = false
	m = press(m, "c", "y")
	has(t, m, "console access: forbidden")
}

func TestSwitchOrg(t *testing.T) {
	f := newFake()
	f.orgs = []client.MyOrg{{Name: "acme", Role: "owner", ZitadelID: "1"}, {Name: "other", Role: "member", ZitadelID: "2", Current: true}}
	var switched []string
	m := start(f, Options{SwitchOrg: func(o client.MyOrg) error {
		switched = append(switched, o.ZitadelID)
		if o.Name == "bad" {
			return errors.New("cannot save")
		}
		return nil
	}})
	m = press(m, "enter", "O")
	if !m.orgs.open || m.orgs.cursor != 1 {
		t.Fatalf("picker %+v", m.orgs)
	}
	has(t, m, "Switch org", "acme", "owner", "in use")
	m = press(m, "k", "j", "up", "enter")
	if fmt.Sprint(switched) != "[1]" || m.screen != screenProjects || m.project.Name != "" {
		t.Fatalf("switched %v screen %v", switched, m.screen)
	}
	has(t, m, "Now in org acme")
	m = press(m, "O", "esc")
	if m.orgs.open {
		t.Fatal("esc keeps the picker")
	}
	f.orgs = []client.MyOrg{{Name: "bad"}}
	m = press(m, "O", "enter")
	has(t, m, "cannot save")
	f.orgs = nil
	m = press(m, "O")
	has(t, m, "You belong to no org.")
	m = press(m, "enter", "esc")
	f.err = errors.New("offline")
	m = press(m, "O")
	has(t, m, "offline")
	if m2 := press(start(newFake(), Options{}), "O"); m2.orgs.open {
		t.Fatal("picker without SwitchOrg")
	}
}

func TestHelpScreen(t *testing.T) {
	m := start(newFake(), Options{})
	m = press(m, "?")
	has(t, m, "switch org", "all heroctl commands", "any key closes")
	m = press(m, "x")
	if m.showHelp {
		t.Fatal("help stays open")
	}
}
