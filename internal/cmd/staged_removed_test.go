package cmd

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
)

// deploy --stage started a version beside production. A script that still passes it
// must stop there: ignoring the flag would put the version straight into production.
func TestDeploy_TheRemovedStageFlagStopsBeforeAnythingIsBuilt(t *testing.T) {
	engineRuns := 0
	orig := runEngine
	t.Cleanup(func() { runEngine = orig })
	runEngine = func(context.Context, io.Writer, string, string, ...string) error {
		engineRuns++
		return nil
	}
	for name, args := range map[string][]string{
		"with a build": {"--project", "app", "--yes", "--stage"},
		"with --image": {"--project", "app", "--yes", "--image", "img:1", "--stage"},
		"--stage=true": {"--project", "app", "--yes", "--image", "img:1", "--stage=true"},
		"a dry run":    {"--project", "app", "--dry-run", "--stage"},
		"with --json":  {"--project", "app", "--yes", "--json", "--stage"},
	} {
		t.Run(name, func(t *testing.T) {
			a := newAppAPI(t)
			writeToml(t, shopToml)
			if err := os.WriteFile("Dockerfile", []byte("FROM scratch\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			r := a.run(t, deployCmd, "", args...)
			if r.err == nil || !strings.Contains(r.err.Error(), "unknown flag: --stage") {
				t.Errorf("err = %v", r.err)
			}
			if len(a.all()) > 0 || engineRuns > 0 {
				t.Errorf("requests %v, engine runs %d; want none", a.all(), engineRuns)
			}
		})
	}
}

// The commands are gone with an error and not with the help and exit status 0.
func TestTheRemovedStagedCommandsAreErrors(t *testing.T) {
	for _, name := range []string{"staged", "promote", "discard"} {
		err := checkSubcommand(newRootCmd(), []string{"deployments", name, "web", "--project", "app"})
		if err == nil || !strings.Contains(err.Error(), `unknown command "`+name+`" for "heroctl deployments"`) {
			t.Errorf("deployments %s: %v", name, err)
		}
	}
}

// Versions staged before the removal keep their status: by ID they are over, and the
// history still lists them.
func TestAnOldStagedOrDiscardedDeploymentIsStillRead(t *testing.T) {
	for _, status := range []string{"staged", "discarded"} {
		t.Run(status, func(t *testing.T) {
			fastWaits(t)
			st := answer(status, "it never served", "")
			// The word alone must end the wait, without the platform's terminal.
			delete(st, "terminal")
			a := &waitAPI{script: []readinessAnswer{st}}
			out, err := runWaitCmd(t, a.server(t), "dep-1", "--project", "app")
			if err == nil || !strings.Contains(err.Error(), status) || strings.Contains(err.Error(), "heroctl logs") {
				t.Errorf("wait: %v\n%s", err, out)
			}
			if a.pollCount() != 1 {
				t.Errorf("polled %d times, want once", a.pollCount())
			}

			rows := []map[string]any{drow("w1", "web", "running"), drow("w2", "web", status)}
			l := &listAPI{history: rows}
			if got := rowsOf(l.run(t, "--history"), "web"); len(got) != 2 || !strings.Contains(got[1], status) {
				t.Errorf("history = %q", got)
			}
			// Without --history, reduced here for an API without the per-app view.
			if got := rowsOf(l.run(t), "web"); len(got) != 1 || !strings.Contains(got[0], "img/web:w1") || strings.Contains(got[0], "newer attempt") {
				t.Errorf("list = %q, want the serving w1 alone", got)
			}
		})
	}
}
