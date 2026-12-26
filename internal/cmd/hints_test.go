package cmd

import (
	"io"
	"strings"
	"testing"
)

func runRoot(t *testing.T, args ...string) error {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := newRootCmd()
	root.SetArgs(args)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	err := root.Execute()
	if err == nil {
		t.Fatalf("heroctl %s: no error", strings.Join(args, " "))
	}
	return withHint(root, err)
}

func TestWrongArgumentsNameTheRightOnes(t *testing.T) {
	for _, args := range [][]string{{"logs"}, {"deployments", "restart"}} {
		got := runRoot(t, args...).Error()
		if !strings.Contains(got, "accepts 1 arg(s), received 0") || !strings.Contains(got, "Usage:\n  heroctl "+strings.Join(args, " ")+" <") {
			t.Errorf("%v: %q", args, got)
		}
	}
}

func TestUnknownCommandSuggestsWhatWasMeant(t *testing.T) {
	for word, want := range map[string]string{
		"env":      "\theroctl deployments env",
		"restart":  "\theroctl deployments restart",
		"delete":   "\theroctl deployments delete",
		"invoices": "\theroctl billing invoices",
		"whoami":   "\theroctl orgs",
		"apps":     "\theroctl deployments list",
		"deply":    "\tdeploy",
		"xyzzy":    "heroctl --help",
	} {
		if got := runRoot(t, word).Error(); !strings.Contains(got, want) {
			t.Errorf("%s: %q does not contain %q", word, got, want)
		}
	}
}

// A name in the table has to be a command, or the hint sends people nowhere.
func TestOtherNamesAreCommands(t *testing.T) {
	root := newRootCmd()
	for word, path := range otherNames {
		found, rest, err := root.Find(strings.Fields(path)[1:])
		if err != nil || len(rest) > 0 || found.CommandPath() != path {
			t.Errorf("%s: %q is no command", word, path)
		}
		if c, _, err := root.Find([]string{word}); err == nil && c != root {
			t.Errorf("%s is a command itself", word)
		}
	}
}

func TestOtherErrorsStayAsTheyAre(t *testing.T) {
	err := io.ErrUnexpectedEOF
	if got := withHint(newRootCmd(), err); got != err {
		t.Errorf("changed to %v", got)
	}
}
