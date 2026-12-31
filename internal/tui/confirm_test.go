package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// The TUI asks "Run heroctl …? (y/n)" first and then hands a real terminal to the
// command. A command that confirms asks again, and that second question is the one
// that names the effect. So the rule: every TUI action whose command confirms keeps
// its y/n (confirm: true) and never passes --yes, --force or -y, which would skip the
// detailed question.

// confirmingCommands are the commands (by their leading arguments) that ask for
// confirmation themselves.
var confirmingCommands = [][]string{
	{"agents", "kill"},
	{"db", "destroy"},
	{"deploy"},
	{"deployments", "delete"},
	{"deployments", "rollback"},
	{"members", "invitations", "revoke"},
	{"members", "remove"},
	{"members", "transfer-owner"},
	{"notifications", "delete"},
	{"projects", "delete"},
	{"sandbox", "delete"},
	{"sandbox", "reset"},
	{"secrets", "delete"},
	{"teams", "delete"},
	{"tokens", "delete"},
	{"tokens", "revoke-agent"},
	{"volumes", "destroy"},
	{"volumes", "rm"},
	{"volumes", "snapshots", "delete"},
	{"volumes", "snapshots", "restore"},
}

func confirmingCommand(args []string) bool {
	for _, c := range confirmingCommands {
		if len(args) >= len(c) && slices.Equal(args[:len(c)], c) {
			return true
		}
	}
	return false
}

func skipsTheQuestion(args []string) bool {
	for _, a := range args {
		if a == "--yes" || a == "-y" || a == "--force" || strings.HasPrefix(a, "--yes=") {
			return true
		}
	}
	return false
}

func TestEveryViewActionOfAConfirmingCommandAsksFirstAndNeverSkipsTheCLI(t *testing.T) {
	var found []string
	for _, views := range [][]viewDef{orgViews, projectViews, appViews} {
		for _, v := range views {
			for _, a := range v.actions {
				if !confirmingCommand(a.args) {
					continue
				}
				found = append(found, strings.Join(a.args[:2], " "))
				name := v.name + "/" + a.label
				if !a.confirm {
					t.Errorf("%s (%v) confirms on the command line, so the TUI must ask first: confirm: true", name, a.args)
				}
				if skipsTheQuestion(a.args) {
					t.Errorf("%s (%v) passes --yes/--force: the command's own question must stay", name, a.args)
				}
			}
		}
	}
	// The table is not empty by accident: these are the actions that exist today.
	for _, want := range []string{"members remove", "members invitations", "teams delete", "tokens delete", "notifications delete",
		"secrets delete", "volumes destroy", "volumes snapshots", "volumes rm", "db destroy", "sandbox delete", "sandbox reset", "deployments rollback"} {
		if !slices.Contains(found, want) {
			t.Errorf("no view action of %q found: has the table changed?", want)
		}
	}
}

func TestEveryKeyActionOfAConfirmingCommandAsksFirstAndNeverSkipsTheCLI(t *testing.T) {
	c := newCapturer()
	m := start(newFake(), c.opts())
	check := func(m Model, want string) {
		t.Helper()
		if m.confirm != "run" || strings.Join(m.pending, " ") != want {
			t.Fatalf("confirm %q pending %v, want a question about %q", m.confirm, m.pending, want)
		}
		if !confirmingCommand(m.pending) {
			t.Fatalf("%v is not in the list of confirming commands", m.pending)
		}
		if skipsTheQuestion(m.pending) {
			t.Errorf("%v skips the command's question", m.pending)
		}
	}
	m = press(m, "D") // projects delete
	check(m, "projects delete shop")
	m = press(m, "n", "enter", "+") // deploy
	check(m, "deploy --project shop")
	m = press(m, "n", "esc", "enter", "enter") // the first app
	m = press(m, "D")                          // deployments delete
	check(m, "deployments delete web --project shop")
}

func TestACommandThatFailedShowsAsFailedInActivity(t *testing.T) {
	c := newCapturer()
	m := start(newFake(), c.opts())
	m = press(m, "enter", "3", "down", "d", "y")
	if len(c.ran) != 1 || c.ran[0] != "secrets delete API_KEY --project shop" {
		t.Fatalf("ran %v", c.ran)
	}
	m = drain(m, commandDoneMsg{err: errors.New("exit status 1")})
	m = press(m, "H")
	line := ""
	for _, l := range strings.Split(plain(m), "\n") {
		if strings.Contains(l, "heroctl secrets delete API_KEY --project shop") {
			line = l
		}
	}
	if !strings.Contains(line, "exit status 1") || strings.HasSuffix(strings.TrimSpace(line), "ok") {
		t.Fatalf("activity line %q: a failed command must not show as ok", line)
	}
}

// The commands behind a staged version are gone, so no view and no key may run them.
func TestNoViewRunsARemovedStagedCommand(t *testing.T) {
	for _, views := range [][]viewDef{orgViews, projectViews, appViews} {
		for _, v := range views {
			lines := [][]string{v.args}
			for _, a := range v.actions {
				lines = append(lines, a.args)
			}
			for _, args := range lines {
				if len(args) > 1 && args[0] == "deployments" && slices.Contains([]string{"staged", "promote", "discard"}, args[1]) {
					t.Errorf("view %q runs %v", v.name, args)
				}
			}
		}
	}
}
