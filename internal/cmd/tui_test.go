package cmd

import (
	"bytes"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/tui"
)

func withInteractive(t *testing.T, on bool, run func(tui.API, tui.Options) error) {
	t.Helper()
	oldI, oldR := interactive, runTUI
	interactive = func() bool { return on }
	runTUI = run
	t.Cleanup(func() { interactive, runTUI = oldI, oldR })
}

// Without a terminal, bare heroctl prints the help and needs no login, so
// scripts and MCP clients see what they always saw.
func TestBareHeroctlWithoutTerminalPrintsHelp(t *testing.T) {
	withInteractive(t, false, func(tui.API, tui.Options) error {
		t.Fatal("TUI started without a terminal")
		return nil
	})
	t.Setenv("HERO_TOKEN", "")
	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs(nil)
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(out.String(), "Available Commands") {
		t.Fatalf("no help:\n%s", out.String())
	}
}

func TestBareHeroctlInTerminalOpensTUI(t *testing.T) {
	started := 0
	withInteractive(t, true, func(api tui.API, opt tui.Options) error {
		started++
		if api == nil || opt.Console == nil || opt.Open == nil || opt.Format == nil || opt.Spark == nil {
			t.Error("TUI started without its pieces")
		}
		return errors.New("done")
	})
	t.Setenv("HERO_TOKEN", "test-token")
	for _, args := range [][]string{nil, {"tui"}} {
		root := newRootCmd()
		root.SetArgs(args)
		if err := root.Execute(); err == nil || err.Error() != "done" {
			t.Fatalf("%v: err = %v", args, err)
		}
	}
	if started != 2 {
		t.Fatalf("started %d times", started)
	}
}

func TestTUIPaletteCommands(t *testing.T) {
	opt := tuiOptions(newRootCmd(), &Deps{})
	byPath := map[string]tui.Command{}
	for _, c := range opt.Commands {
		byPath[c.Path] = c
	}
	if c, ok := byPath["deployments list"]; !ok || !c.Project {
		t.Errorf("deployments list = %+v", c)
	}
	if c, ok := byPath["balance"]; !ok || c.Project {
		t.Errorf("balance = %+v", c)
	}
	// Its --project is <project-id>:<role>; the palette would write the project's name there.
	if c, ok := byPath["members invite"]; !ok || c.Project {
		t.Errorf("members invite = %+v", c)
	}
	for _, skip := range []string{"tui", "help", "deployments"} {
		if _, ok := byPath[skip]; ok {
			t.Errorf("%s is in the palette", skip)
		}
	}
	run := opt.Run([]string{"logs", "web; rm -rf /"})
	if got := run.Args[len(run.Args)-2:]; got[0] != "logs" || got[1] != "web; rm -rf /" {
		t.Fatalf("args = %q", run.Args)
	}
	sh := exec.Command("/bin/sh", "-c", pauseScript, "echo", "a b", "$HOME")
	sh.Stdin = strings.NewReader("\n")
	out, err := sh.Output()
	if err != nil || !strings.HasPrefix(string(out), "a b $HOME\n") {
		t.Fatalf("pause script ran %q, %v", out, err)
	}
}

func TestTUIConsoleCommand(t *testing.T) {
	opt := tuiOptions(newRootCmd(), &Deps{})
	for kind, want := range map[string]string{"": "console web --project shop", "sandbox": "sandbox console web --project shop"} {
		c := opt.Console("shop", "web", kind)
		if got := strings.Join(c.Args[4:], " "); got != want || c.Args[2] != pauseOnErrorScript {
			t.Errorf("%q: console args = %q", kind, c.Args)
		}
	}
}

func TestTUIChildEnvAndRequired(t *testing.T) {
	root := newRootCmd()
	if err := root.ParseFlags([]string{"--token", "tok123", "--workspace", "ws1"}); err != nil {
		t.Fatal(err)
	}
	env := strings.Join(childEnv(root, nil), "\n")
	if !strings.Contains(env, "HERO_TOKEN=tok123") || !strings.Contains(env, "HERO_WORKSPACE=ws1") {
		t.Fatal("token or workspace not passed on")
	}
	run := tuiOptions(root, &Deps{}).Run([]string{"balance"})
	if strings.Contains(strings.Join(run.Args, " "), "tok123") {
		t.Fatal("token on the command line")
	}
	if !strings.Contains(strings.Join(run.Env, "\n"), "HERO_TOKEN=tok123") {
		t.Fatal("run lacks the token")
	}
	plain := strings.Join(childEnv(newRootCmd(), nil), "\n")
	if strings.Contains(plain, "tok123") {
		t.Fatal("token leaked into a plain env")
	}
	for _, c := range paletteCommands(newRootCmd()) {
		for _, r := range c.Required {
			if r == "project" {
				t.Errorf("%s lists project as required", c.Path)
			}
		}
		if c.Path == "notifications add" && len(c.Required) == 0 {
			t.Error("notifications add has no required flags")
		}
	}
}

func TestTUICaptureAndCopy(t *testing.T) {
	opt := tuiOptions(newRootCmd(), &Deps{})
	// The test binary stands in for heroctl: with no test to run it prints PASS.
	out, err := opt.Capture([]string{"-test.run=^$"})
	if err != nil || !strings.Contains(out, "PASS") {
		t.Fatalf("capture %q %v", out, err)
	}
	if _, err := opt.Capture([]string{"-test.bogus"}); err == nil {
		t.Fatal("a failing command gave no error")
	}
	old := clipboardProgram
	clipboardProgram = "true"
	t.Cleanup(func() { clipboardProgram = old })
	if err := copyText("x"); err != nil {
		t.Fatal(err)
	}
}

// The TUI runs a command through the pause script and learns how it went from the
// script's exit status. It must be the command's, not the status of the final read.
func TestPauseScriptsKeepTheStatusOfTheCommand(t *testing.T) {
	for _, tc := range []struct {
		name, script, cmd string
		stdin             string
		want              int
	}{
		{"pause: failing command", pauseScript, "exit 3", "\n", 3},
		{"pause: failing command, stdin closed", pauseScript, "exit 3", "", 3},
		{"pause: succeeding command", pauseScript, "exit 0", "\n", 0},
		{"pause on error: failing command", pauseOnErrorScript, "exit 3", "\n", 3},
		{"pause on error: failing command, stdin closed", pauseOnErrorScript, "exit 3", "", 3},
		{"pause on error: succeeding command", pauseOnErrorScript, "exit 0", "\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// "$0" is the heroctl binary of the real script; here a script that ends as asked.
			c := exec.Command("/bin/sh", "-c", tc.script, "/bin/sh", "-c", tc.cmd) // #nosec G204 -- test
			c.Stdin = strings.NewReader(tc.stdin)
			var out bytes.Buffer
			c.Stdout, c.Stderr = &out, &out
			err := c.Run()
			got := 0
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				got = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("exit status %d, want %d\n%s", got, tc.want, out.String())
			}
			if tc.script == pauseScript && !strings.Contains(out.String(), "press enter to return") {
				t.Errorf("output %q", out.String())
			}
			if tc.script == pauseOnErrorScript && tc.want == 0 && strings.Contains(out.String(), "press enter") {
				t.Errorf("a succeeding command must not pause: %q", out.String())
			}
		})
	}
}
