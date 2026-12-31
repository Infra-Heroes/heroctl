package cmd

import (
	"context"
	"fmt"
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

// A hero-api from before the removal still answers with the staged version. Nothing
// shows it: the commands to decide on it are gone.
func TestAStagedVersionInAnAnswerIsNotShown(t *testing.T) {
	staged := map[string]any{"id": "w4", "status": "staged", "image": "img/web:w4", "created_at": t1, "next_url": "https://web--next.example"}
	row := drow("w2", "web", "running")
	row["is_serving"], row["attempt_count"], row["staged"] = true, 2, staged
	l := &listAPI{perApp: []map[string]any{row}}
	d := &detailAPI{
		detail: withKeys(drow("w2", "web", "running"), "staged", staged,
			"serving", map[string]any{"id": "w2", "status": "running", "image": "img/web:w2"}),
		readiness: map[string]map[string]any{"w2": {"readiness": "ready", "ready": true}},
	}
	api := newAppAPI(t).on("GET "+projPath+"/deployments", []any{row})
	outputs := map[string]string{
		"list": l.run(t), "list --json": listRun(t, l, "--json").stdout, "get": d.run(t),
	}
	_, got := getJSON(t, d)
	outputs["get --json"] = fmt.Sprint(got)
	for _, tool := range []string{"list_deployments", "get_deployment"} {
		outputs["mcp "+tool] = fmt.Sprint(mcpWeb(t, api, tool))
	}
	for name, out := range outputs {
		if !strings.Contains(out, "img/web:w2") {
			t.Errorf("%s does not show the app:\n%s", name, out)
		}
		for _, not := range []string{"taged", "next_url", "--next", "w4"} {
			if strings.Contains(out, not) {
				t.Errorf("%s says %q:\n%s", name, not, out)
			}
		}
	}
}
