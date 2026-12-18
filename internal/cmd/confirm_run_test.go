package cmd

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// confirmRun is one run of a confirming command.
type confirmRun struct {
	cmdRun
	rec *recorder
	// procStdout is what reached the process's own stdout, which is not for commands.
	procStdout string
}

func runConfirm(t *testing.T, tc confirmCase, tty bool, stdin string, extra ...string) confirmRun {
	t.Helper()
	setTTY(t, tty)
	rec := &recorder{vols: tc.vols}
	if rec.vols == nil {
		rec.vols = defaultVols()
	}
	srv := rec.server(t)
	if tc.stubScripts {
		old := runVolumeScript
		runVolumeScript = func(context.Context, *Deps, string, string, []string, io.Reader, io.Writer) (int, error) {
			rec.add("SCRIPT")
			return 0, nil
		}
		t.Cleanup(func() { runVolumeScript = old })
	}

	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStdout := os.Stdout
	os.Stdout = pw
	done := make(chan string)
	go func() { b, _ := io.ReadAll(pr); done <- string(b) }()

	top := tc.root(newTestDeps(srv))
	args := append([]string{top.Name()}, append(append([]string(nil), tc.args...), extra...)...)
	r := runUnder(t, context.Background(), top, stdin, args...)

	os.Stdout = oldStdout
	_ = pw.Close()
	proc := <-done
	_ = pr.Close()
	return confirmRun{cmdRun: r, rec: rec, procStdout: proc}
}

func TestConfirm_NoTerminalAndNoYesRefusesBeforeAnyRequest(t *testing.T) {
	for _, tc := range confirmCases() {
		t.Run(tc.name, func(t *testing.T) {
			for _, stdin := range []string{"", "y\n"} {
				r := runConfirm(t, tc, false, stdin)
				if r.err == nil {
					t.Fatalf("stdin %q: no terminal and no --yes must fail", stdin)
				}
				if r.err.Error() != tc.noTerminal {
					t.Errorf("error = %q\nwant    %q", r.err, tc.noTerminal)
				}
				if !strings.Contains(r.err.Error(), tc.retry) && !strings.Contains(tc.noTerminal, "run again with --yes") {
					t.Errorf("error %q does not name %q", r.err, tc.retry)
				}
				if got := r.rec.all(); len(got) != 0 {
					t.Errorf("requests = %v, want none: the refusal comes first", got)
				}
				if r.stdout != "" || r.procStdout != "" {
					t.Errorf("stdout %q, process stdout %q", r.stdout, r.procStdout)
				}
				mustNotContain(t, "stderr", r.stderr, "[y/N]", "Aborted")
			}
		})
	}
}

func TestConfirm_YesSendsExactlyTheChange(t *testing.T) {
	for _, tc := range confirmCases() {
		t.Run(tc.name, func(t *testing.T) {
			flags := []string{"--yes", "-y"}
			if tc.force {
				flags = append(flags, "--force")
			}
			for _, flag := range flags {
				for _, tty := range []bool{false, true} {
					r := runConfirm(t, tc, tty, "", flag)
					if r.err != nil {
						t.Fatalf("%s tty=%v: %v", flag, tty, r.err)
					}
					if got := r.rec.changes(); !reflect.DeepEqual(got, tc.changes) {
						t.Errorf("%s tty=%v: changes = %v, want %v", flag, tty, got, tc.changes)
					}
					if r.stdout != tc.success {
						t.Errorf("%s tty=%v: stdout = %q, want %q", flag, tty, r.stdout, tc.success)
					}
					if r.stderr != "" || r.procStdout != "" {
						t.Errorf("%s tty=%v: asked or wrote anyway: stderr %q, process stdout %q", flag, tty, r.stderr, r.procStdout)
					}
				}
			}
		})
	}
}

func TestConfirm_ATerminalIsAskedOnStderr(t *testing.T) {
	for _, tc := range confirmCases() {
		t.Run(tc.name, func(t *testing.T) {
			question := tc.prompt + " [y/N] "
			for _, stdin := range []string{"n\n", "\n", "no\n", "sure\n", ""} {
				r := runConfirm(t, tc, true, stdin)
				if r.err != nil {
					t.Fatalf("stdin %q: declining is not an error: %v", stdin, r.err)
				}
				if got := r.rec.changes(); len(got) != 0 {
					t.Errorf("stdin %q: declined, yet %v", stdin, got)
				}
				if want := question + "Aborted.\n"; r.stderr != want {
					t.Errorf("stdin %q: stderr = %q, want %q", stdin, r.stderr, want)
				}
				if r.stdout != "" || r.procStdout != "" {
					t.Errorf("stdin %q: stdout %q, process stdout %q: the prompt belongs on stderr", stdin, r.stdout, r.procStdout)
				}
			}
			for _, stdin := range []string{"y\n", "yes\n", "Y\n"} {
				r := runConfirm(t, tc, true, stdin)
				if r.err != nil {
					t.Fatalf("stdin %q: %v", stdin, r.err)
				}
				if got := r.rec.changes(); !reflect.DeepEqual(got, tc.changes) {
					t.Errorf("stdin %q: changes = %v, want %v", stdin, got, tc.changes)
				}
				if r.stderr != question {
					t.Errorf("stdin %q: stderr = %q, want %q", stdin, r.stderr, question)
				}
				if n := strings.Count(r.stderr, "[y/N]"); n != 1 {
					t.Errorf("stdin %q: [y/N] shown %d times", stdin, n)
				}
				if r.stdout != tc.success || r.procStdout != "" {
					t.Errorf("stdin %q: stdout = %q (want %q), process stdout %q", stdin, r.stdout, tc.success, r.procStdout)
				}
			}
		})
	}
}

// The command with the flag the help promises: --yes/-y, documented, --force hidden
// where it existed before.
func TestConfirm_HelpDocumentsYesAndHidesForce(t *testing.T) {
	for _, tc := range confirmCases() {
		t.Run(tc.name, func(t *testing.T) {
			top := tc.root(newTestDeps(httptest.NewServer(http.NotFoundHandler())))
			c, _, err := top.Find(tc.args)
			if err != nil || c == top {
				t.Fatalf("command not found: %v", err)
			}
			yes := c.Flags().Lookup("yes")
			if yes == nil || yes.Shorthand != "y" || yes.Hidden || yes.Usage == "" {
				t.Fatalf("--yes = %+v", yes)
			}
			if tc.name != "agents kill" && tc.name != "deployments delete" && !strings.Contains(yes.Usage, "needed without a terminal") &&
				!strings.Contains(yes.Usage, "Do not ask for confirmation") {
				t.Errorf("--yes usage = %q", yes.Usage)
			}
			force := c.Flags().Lookup("force")
			switch {
			case tc.force && (force == nil || !force.Hidden):
				t.Errorf("--force must stay, hidden: %+v", force)
			case !tc.force && force != nil:
				t.Errorf("--force is new here: %+v", force)
			}
			if strings.Contains(c.UsageString(), "--force") {
				t.Errorf("--force shows in the usage:\n%s", c.UsageString())
			}
			if tc.name == "agents kill" || tc.name == "deployments delete" || strings.HasPrefix(tc.name, "sandbox") {
				return // their help predates this package and is not changed
			}
			if !strings.Contains(c.Long, "--yes") || !strings.Contains(strings.ToLower(c.Long), "without a terminal") || !strings.Contains(strings.ToLower(c.Long), "asks first") {
				t.Errorf("Long does not say that it asks, and refuses without a terminal unless --yes: %q", c.Long)
			}
			if !strings.Contains(c.Example, "--yes") {
				t.Errorf("Example lacks --yes: %q", c.Example)
			}
		})
	}
}

// --json never asks, not even on a terminal: it needs --yes, and the refusal says only
// what applies to --json.
func TestConfirm_JSONRefusalWordingOfTheNewCommandsNeverMentionsATerminal(t *testing.T) {
	// The commands of this package do not take --json yet (parts b and c convert them),
	// so the wording is checked on the helper they all share; rollback and deploy
	// check it on their own commands.
	for _, tty := range []bool{true, false} {
		setTTY(t, tty)
		c := &cobra.Command{Use: "x", RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := confirmDestructiveWith(cmd, false, "Sure?", errors.New("no terminal here"), "heroctl x --yes")
			return err
		}}
		markJSON(c)
		r := runUnder(t, context.Background(), c, "y\n", "x", "--json")
		want := "with --json nothing is asked, so --yes is required; to go ahead, run: heroctl x --yes --json"
		if r.err == nil || r.err.Error() != want {
			t.Errorf("tty=%v: error = %v, want %q", tty, r.err, want)
		}
		mustNotContain(t, "output", r.stdout+r.stderr, "[y/N]")
	}
	// Without --json the caller's error comes back unchanged.
	setTTY(t, false)
	c := &cobra.Command{Use: "x", RunE: func(cmd *cobra.Command, _ []string) error {
		_, err := confirmDestructiveWith(cmd, false, "Sure?", errors.New("no terminal here"), "heroctl x --yes")
		return err
	}}
	if r := runUnder(t, context.Background(), c, "", "x"); r.err == nil || r.err.Error() != "no terminal here" {
		t.Errorf("error = %v", r.err)
	}
}

func TestProjectsDelete_AProjectWithVolumesIsNotDeletedAndNothingIsStopped(t *testing.T) {
	tc := confirmCases()[4]
	if tc.name != "projects delete" {
		t.Fatalf("case %q", tc.name)
	}
	tc.vols = []map[string]any{{"id": "vol-1", "name": "a", "size_gb": 1}, {"id": "vol-2", "name": "b", "size_gb": 1}}
	for _, tty := range []bool{true, false} {
		for _, extra := range [][]string{nil, {"--yes"}} {
			if !tty && extra == nil {
				continue // refused for the missing terminal before it looks
			}
			r := runConfirm(t, tc, tty, "y\n", extra...)
			want := `project "app" still has 2 volume(s) (a, b); a project with volumes cannot be deleted, and the server would stop its apps before refusing. Remove them first: heroctl volumes destroy <name> --project app`
			if r.err == nil || r.err.Error() != want {
				t.Errorf("tty=%v %v: error = %v\nwant %q", tty, extra, r.err, want)
			}
			if got := r.rec.changes(); len(got) != 0 {
				t.Errorf("tty=%v %v: sent %v", tty, extra, got)
			}
			if r.stdout != "" || strings.Contains(r.stderr, "[y/N]") {
				t.Errorf("tty=%v %v: stdout %q, stderr %q: it must fail before asking", tty, extra, r.stdout, r.stderr)
			}
		}
	}
}

func TestAgentsKill_ShowsTheQuestionOnce(t *testing.T) {
	var tc confirmCase
	for _, c := range confirmCases() {
		if c.name == "agents kill" {
			tc = c
		}
	}
	r := runConfirm(t, tc, true, "n\n")
	if n := strings.Count(r.stderr, "[y/N]"); n != 1 {
		t.Errorf("[y/N] shown %d times: %q", n, r.stderr)
	}
}

// preview delete is run by CI when a pull request closes, so it never asks.
func TestConfirm_PreviewDeleteStaysWithoutAQuestion(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	c := previewDeleteCmd(newTestDeps(srv))
	if c.Flags().Lookup("yes") != nil {
		t.Error("preview delete must not take --yes: CI runs it without")
	}
	mustContain(t, "Long", c.Long, "does not ask for confirmation, because CI runs it when a pull request closes")
}
