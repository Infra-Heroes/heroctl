package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

// The tests that run every converted command of this package the same way.

// convertedPaths are the commands this package converted: every one has a case.
var convertedPaths = []string{
	"heroctl db destroy", "heroctl db list",
	"heroctl deployments alerts delete", "heroctl deployments alerts list", "heroctl deployments alerts set",
	"heroctl deployments autoscale", "heroctl deployments requests",
	"heroctl deployments console-access", "heroctl deployments delete", "heroctl deployments discard",
	"heroctl deployments env list", "heroctl deployments env set", "heroctl deployments env unset",
	"heroctl deployments events", "heroctl deployments metrics", "heroctl deployments promote",
	"heroctl deployments restart", "heroctl deployments schedule", "heroctl deployments staged",
	"heroctl deployments start", "heroctl deployments stop", "heroctl deployments update",
	"heroctl domains challenge", "heroctl domains list", "heroctl domains verify",
	"heroctl images delete", "heroctl images list",
	"heroctl jobs list", "heroctl jobs run", "heroctl jobs runs",
	"heroctl network add", "heroctl network remove", "heroctl network set", "heroctl network show",
	"heroctl sandbox create", "heroctl sandbox delete", "heroctl sandbox list", "heroctl sandbox reset",
	"heroctl sandbox start", "heroctl sandbox stop",
	"heroctl secrets delete", "heroctl secrets list", "heroctl secrets set",
	"heroctl volumes cp", "heroctl volumes create", "heroctl volumes destroy", "heroctl volumes list",
	"heroctl volumes ls", "heroctl volumes resize", "heroctl volumes rm",
	"heroctl volumes snapshots create", "heroctl volumes snapshots delete", "heroctl volumes snapshots list",
	"heroctl volumes snapshots restore", "heroctl volumes snapshots schedule",
}

func appCases() []jsonCase {
	var all []jsonCase
	for _, g := range [][]jsonCase{deploymentCases(), volumeCases(), dbCases(), domainCases(), jobCases(),
		operationCases(), networkCases(), secretCases(), sandboxCases(), imageCases()} {
		all = append(all, g...)
	}
	return all
}

// pathOfCase is the command path a case runs: the root's name and the arguments up
// to the first one that is not a command word.
func commandOfCase(root *cobra.Command, c jsonCase) *cobra.Command {
	top := c.root(&Deps{})
	found, _, err := top.Find(c.args)
	if err != nil || found == nil {
		return nil
	}
	return commandByPath(root, "heroctl "+found.CommandPath())
}

func TestAppJSON_EveryConvertedCommandHasACaseIsMarkedAndDocumentsItsFields(t *testing.T) {
	root := newRootCmd()
	covered := map[string]bool{}
	for _, c := range appCases() {
		cmd := commandOfCase(root, c)
		if cmd == nil {
			t.Errorf("%s: command not found", c.name)
			continue
		}
		covered[cmd.CommandPath()] = true
	}
	for _, p := range convertedPaths {
		cmd := commandByPath(root, p)
		if cmd == nil {
			t.Errorf("%s: no such command", p)
			continue
		}
		if !covered[p] {
			t.Errorf("%s has no case", p)
		}
		if !supportsJSON(cmd) {
			t.Errorf("%s does not declare --json", p)
		}
		mustContain(t, p+" help", cmd.Long, "With --json it prints", jsonFailureHelp)
	}
	if len(convertedPaths) != 55 {
		t.Errorf("%d commands, the scope is 55", len(convertedPaths))
	}
}

func TestAppJSON_EveryCommandPrintsOneValueWithTheDocumentedKeys(t *testing.T) {
	for _, c := range appCases() {
		t.Run(c.name, func(t *testing.T) {
			api := c.prepare(t)
			r := api.run(t, c.root, c.stdin, append(append([]string{}, c.args...), "--json")...)
			if r.err != nil {
				t.Fatalf("%v\nstderr: %s", r.err, r.stderr)
			}
			c.checkResult(t, api, r.stdout)
			sameRequests(t, "changes", api.changes(), c.changes)
			mustNotContain(t, "stderr", r.stderr, "[y/N]", "Aborted")
		})
	}
}

func TestAppJSON_AFailingCallBeforeAnythingChangedHasNoOutput(t *testing.T) {
	for _, c := range appCases() {
		if c.noFail {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			api := c.prepare(t)
			api.failAfterProject = true
			r := api.run(t, c.root, c.stdin, append(append([]string{}, c.args...), "--json")...)
			if r.err == nil {
				t.Fatalf("exit 0; stdout %q", r.stdout)
			}
			if r.stdout != "" {
				t.Errorf("stdout = %q, want nothing", r.stdout)
			}
		})
	}
}

func TestAppJSON_AChangeThatFailsHasNoResult(t *testing.T) {
	for _, c := range appCases() {
		if len(c.changes) == 0 || strings.HasPrefix(c.name, "db destroy") {
			// A change that fails after something was deleted is tested on its own.
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			api := c.prepare(t)
			api.failChanges = true
			r := api.run(t, c.root, c.stdin, append(append([]string{}, c.args...), "--json")...)
			if r.err == nil {
				t.Fatalf("exit 0; stdout %q", r.stdout)
			}
			if r.stdout != "" {
				t.Errorf("stdout = %q, want nothing", r.stdout)
			}
		})
	}
}

// The destructive commands, with --json and without --yes.
func TestAppJSON_DestructiveCommandsRefuseWithoutYesEvenOnATerminal(t *testing.T) {
	cases := append([]jsonCase{}, appCases()...)
	for _, name := range []string{"secrets delete", "volumes destroy", "db destroy", "deployments delete", "sandbox delete", "sandbox reset",
		"volumes snapshots delete", "volumes snapshots restore", "volumes rm", "images delete"} {
		c := caseNamed(t, cases, name)
		for _, tty := range []bool{true, false} {
			t.Run(name, func(t *testing.T) {
				setTTY(t, tty)
				api := c.prepare(t)
				var args []string
				for _, a := range c.args {
					if a != "--yes" {
						args = append(args, a)
					}
				}
				r := api.run(t, c.root, "y\n", append(args, "--json")...)
				if r.err == nil || !strings.Contains(r.err.Error(), "with --json nothing is asked, so --yes is required; to go ahead, run: ") ||
					!strings.HasSuffix(r.err.Error(), "--yes --json") && !strings.Contains(r.err.Error(), "--yes -r --json") {
					t.Fatalf("tty=%v: err = %v", tty, r.err)
				}
				if r.stdout != "" {
					t.Errorf("stdout = %q", r.stdout)
				}
				mustNotContain(t, "stderr", r.stderr, "[y/N]")
				if got := api.all(); len(got) != 0 {
					t.Errorf("requests = %v, want none", got)
				}
			})
		}
	}
}

// ── what the commands print without --json ───────────────────────────────────

// textViaCmdOut is true when the commands write their text to their own stdout (so a
// test can capture it) and not to the process's.
const textViaCmdOut = true

func TestAppText_DefaultOutputIsUnchanged(t *testing.T) {
	old := time.Local
	time.Local = time.UTC // jobs runs shows local times
	t.Cleanup(func() { time.Local = old })
	for _, c := range appCases() {
		t.Run(c.name, func(t *testing.T) {
			setTTY(t, false)
			api := c.prepare(t)
			r := runCaptured(t, func() cmdRun { return api.run(t, c.root, c.stdin, c.args...) })
			if r.err != nil {
				t.Fatalf("%v\nstderr: %s", r.err, r.stderr)
			}
			got := r.stdout + r.procStdout
			want, ok := appTexts[c.name]
			if !ok {
				t.Fatalf("GOLDEN %q: %q,", c.name, got)
			}
			if got != want {
				t.Errorf("stdout differs\n got: %q\nwant: %q", got, want)
			}
			if textViaCmdOut && r.procStdout != "" {
				t.Errorf("wrote to the process's stdout: %q", r.procStdout)
			}
			sameRequests(t, "changes", api.changes(), c.changes)
			if c.name != "volumes cp upload" && c.name != "volumes cp download" {
				if strings.Contains(r.stderr, "{") {
					t.Errorf("stderr = %q", r.stderr)
				}
			}
		})
	}
}

// The three outputs the TUI reads by position or by header must stay byte for byte.
func TestAppText_TheTablesTheTUIParsesAreByteExact(t *testing.T) {
	old := time.Local
	time.Local = time.UTC // volumes ls shows local times
	t.Cleanup(func() { time.Local = old })
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"db list", []string{"list", "--project", "app"},
			"DATABASE  ENGINE    FOR APP  STATUS   IMAGE\n" +
				"cache     redis     -        stopped  redis:7\n" +
				"shop-db   postgres  shop     running  postgres:17-alpine\n"},
		{"jobs list", []string{"list", "--project", "app"},
			"JOB          SCHEDULE     TIMEZONE       TIMEOUT  STATUS\n" +
				"report       */5 * * * *  UTC                     running\n" +
				"web-cleanup  0 3 * * *    Europe/Berlin  10m      running\n"},
		{"volumes ls", []string{"ls", "web", "--project", "app"},
			"TYPE   SIZE  MODIFIED          NAME\n" +
				"dir    -     2023-11-14 22:13  img\n" +
				"file   12    2023-11-14 22:14  a.txt\n" +
				"link   4     2023-11-14 22:15  l\n" +
				"other  0     1970-01-01 00:00  p\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := caseNamed(t, appCases(), tc.name)
			api := c.prepare(t)
			r := runCaptured(t, func() cmdRun { return api.run(t, c.root, "", tc.args...) })
			if r.err != nil {
				t.Fatal(r.err)
			}
			if got := r.stdout + r.procStdout; got != tc.want {
				t.Errorf("got:\n%q\nwant:\n%q", got, tc.want)
			}
		})
	}
}

// A list with nothing in it is an empty array, not null and not text.
func TestAppJSON_EmptyListsAreEmptyArrays(t *testing.T) {
	const web = projPath + "/deployments/web"
	for _, tc := range []struct {
		name   string
		root   func(*Deps) *cobra.Command
		args   []string
		routes map[string]any
	}{
		{"alerts list", deploymentsCmd, []string{"alerts", "list", "web"}, map[string]any{"GET " + web + "/alerts": map[string]any{"alerts": []any{}}}},
		{"alerts list without the key", deploymentsCmd, []string{"alerts", "list", "web"}, map[string]any{"GET " + web + "/alerts": map[string]any{}}},
		{"env list", deploymentsCmd, []string{"env", "list", "web"}, map[string]any{"GET " + web: map[string]any{"id": "d1", "app_name": "web"}}},
		{"db list", dbCmd, []string{"list"}, map[string]any{"GET " + projPath + "/deployments": []any{}}},
		{"db list without databases", dbCmd, []string{"list"}, map[string]any{"GET " + projPath + "/deployments": dbDeployments[:1]}},
		{"domains list", domainsCmd, []string{"list"}, map[string]any{"GET " + projPath + "/deployments": []any{}}},
		{"images list", imagesCmd, []string{"list"}, map[string]any{"GET " + projPath + "/images": []any{}}},
		{"jobs list", jobsCmd, []string{"list"}, map[string]any{"GET " + projPath + "/deployments": jobDeployments[:1]}},
		{"jobs runs", jobsCmd, []string{"runs", "web-cleanup"}, map[string]any{"GET " + projPath + "/deployments/web-cleanup/runs": map[string]any{}}},
		{"sandbox list", sandboxCmd, []string{"list"}, map[string]any{"GET " + projPath + "/deployments": jobDeployments[:1]}},
		{"secrets list", secretsCmd, []string{"list"}, map[string]any{"GET " + projPath + "/secrets": []any{}}},
		{"volumes list", volumesCmd, []string{"list"}, map[string]any{"GET " + projPath + "/volumes": []any{}}},
		{"snapshots list", volumesCmd, []string{"snapshots", "list", "data"}, map[string]any{
			"GET " + projPath + "/volumes": []any{volData}, "GET " + projPath + "/volumes/vol-1/snapshots": map[string]any{"snapshots": []any{}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newAppAPI(t)
			for k, v := range tc.routes {
				api.on(k, v)
			}
			r := api.run(t, tc.root, "", append(append([]string{}, tc.args...), "--project", "app", "--json")...)
			if r.err != nil {
				t.Fatal(r.err)
			}
			if got := jsonArray(t, r.stdout); len(got) != 0 {
				t.Errorf("items = %v", got)
			}
			if strings.TrimSpace(r.stdout) != "[]" {
				t.Errorf("stdout = %q, want []", r.stdout)
			}
			// The hint of the text mode is not printed in any stream.
			mustNotContain(t, "output", r.stdout+r.stderr, "No ", "no ")
		})
	}
}
