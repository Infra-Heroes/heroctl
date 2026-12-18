package cmd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"
)

// ── --json on commands that do not support it ────────────────────────────────

func TestJSONOnAnUnmarkedCommandIsRefusedBeforeAnything(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Setenv("HERO_API_URL", srv.URL)
	t.Setenv("HERO_TOKEN", "t")
	// Every real command is marked or an exception (TestEveryCommandSupportsJSONOrIsAnException),
	// so the guard is tried on one that was added without either.
	var ran atomic.Bool
	root := newRootCmd()
	root.AddCommand(&cobra.Command{Use: "unmarked", RunE: func(*cobra.Command, []string) error { ran.Store(true); return nil }})
	var out, errOut syncBuffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs([]string{"unmarked", "--json"})
	err := root.ExecuteContext(context.Background())
	if want := "heroctl unmarked does not support --json yet"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if out.String() != "" || ran.Load() {
		t.Errorf("stdout = %q, ran = %v", out.String(), ran.Load())
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("%d requests reached the API", n)
	}
}

// An exception says why, and nothing runs.
func TestJSONOnAnExceptionIsRefusedWithItsReason(t *testing.T) {
	root := newRootCmd()
	var out, errOut syncBuffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs([]string{"logs", "web", "--json"})
	err := root.ExecuteContext(context.Background())
	if want := "heroctl logs does not support --json: " + reasonLogs; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if out.String() != "" {
		t.Errorf("stdout = %q", out.String())
	}
}

// checkJSONTree walks the tree under root and reports every runnable command (the
// root and hidden ones included) that is not accounted for: it must support --json or
// be a permanent exception. It also reports a command that is both.
func checkJSONTree(root *cobra.Command) []string {
	var problems []string
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		path := c.CommandPath()
		if c.Runnable() {
			marked, exception := supportsJSON(c), jsonException(c) != ""
			switch {
			case marked && exception:
				problems = append(problems, path+" is marked as supporting --json and as an exception")
			case !marked && !exception:
				problems = append(problems, path+" neither supports --json nor is a listed exception")
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	sort.Strings(problems)
	return problems
}

func TestEveryCommandSupportsJSONOrIsAnException(t *testing.T) {
	root := newRootCmd()
	for _, p := range checkJSONTree(root) {
		t.Error(p)
	}
	if f := root.PersistentFlags().Lookup("json"); f == nil || f.Value.Type() != "bool" {
		t.Errorf("no persistent --json flag on the root: %+v", f)
	}
}

func TestTheJSONTreeCheckFailsForACommandThatIsNeitherMarkedNorAnException(t *testing.T) {
	build := func() (root, marked, excepted, plain, container *cobra.Command) {
		run := func(*cobra.Command, []string) error { return nil }
		root = &cobra.Command{Use: "heroctl", RunE: run}
		marked = &cobra.Command{Use: "marked", RunE: run}
		excepted = &cobra.Command{Use: "excepted", RunE: run}
		plain = &cobra.Command{Use: "plain", RunE: run}
		container = &cobra.Command{Use: "group"} // not runnable: needs nothing
		markJSON(marked)
		markNoJSON(excepted, "it is interactive")
		markNoJSON(root, "it starts the interactive TUI")
		container.AddCommand(&cobra.Command{Use: "inner", Hidden: true, RunE: run})
		root.AddCommand(marked, excepted, plain, container)
		return
	}
	root, _, _, _, _ := build()
	got := checkJSONTree(root)
	want := []string{"heroctl group inner neither supports --json nor is a listed exception", "heroctl plain neither supports --json nor is a listed exception"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("problems = %q, want %q", got, want)
	}
	// Marking the two that were missing is all it takes.
	markJSON(commandByPath(root, "heroctl plain"))
	markJSON(commandByPath(root, "heroctl group inner"))
	if got := checkJSONTree(root); len(got) != 0 {
		t.Errorf("with both marked: %q", got)
	}
	// Both marks on one command is a mistake.
	_, marked, _, _, _ := build()
	markNoJSON(marked, "x")
	root2 := &cobra.Command{Use: "heroctl", RunE: func(*cobra.Command, []string) error { return nil }}
	markNoJSON(root2, "x")
	root2.AddCommand(marked)
	got = checkJSONTree(root2)
	if len(got) != 1 || !strings.Contains(got[0], "marked as supporting --json and as an exception") {
		t.Errorf("problems = %q", got)
	}
}

func TestTheRootHelpListsTheExceptionsThatAreMarked(t *testing.T) {
	root := newRootCmd()
	annotated := map[string]string{} // short name -> reason
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if r := jsonException(c); r != "" {
			name := strings.TrimPrefix(c.CommandPath(), "heroctl ")
			if c == root {
				name = rootName
			}
			annotated[name] = r
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	listed := map[string]string{}
	for _, line := range strings.Split(root.Long, "\n") {
		if !strings.HasPrefix(line, "  ") {
			continue
		}
		names, reason, ok := strings.Cut(strings.TrimSpace(line), ": ")
		if !ok {
			t.Fatalf("help line %q has no reason", line)
		}
		for _, n := range strings.Split(names, ", ") {
			listed[n] = reason
		}
	}
	if !reflect.DeepEqual(listed, annotated) {
		t.Errorf("the root help lists\n %v\nthe marked exceptions are\n %v", listed, annotated)
	}
	if len(annotated) != 10 {
		t.Errorf("%d exceptions: %v", len(annotated), annotated)
	}
	mustContain(t, "root help", root.Long, "--json", "stdout")
}

func TestJSONOnAnExceptionNamesTheReasonAndSendsNothing(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Setenv("HERO_API_URL", srv.URL)
	t.Setenv("HERO_TOKEN", "t")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"logs", "web", "--project", "p", "--json"}, "heroctl logs does not support --json: it passes the app's log lines through as they come"},
		{[]string{"logs", "web", "--project", "p", "-f", "--json"}, "heroctl logs does not support --json: it passes the app's log lines through as they come"},
		{[]string{"--json"}, "heroctl does not support --json: it starts the interactive TUI"},
		{[]string{"tui", "--json"}, "heroctl tui does not support --json: it starts the interactive TUI"},
		{[]string{"console", "web", "--project", "p", "--json"}, "heroctl console does not support --json: it opens an interactive session"},
		{[]string{"sandbox", "exec", "dev", "--project", "p", "--json", "--", "ls"}, "heroctl sandbox exec does not support --json: it prints the output of the command it runs"},
		{[]string{"login", "--json"}, "heroctl login does not support --json: it is interactive"},
		{[]string{"mcp", "--json"}, "heroctl mcp does not support --json: it speaks the MCP protocol on stdin and stdout"},
	} {
		root := newRootCmd()
		var out, errOut syncBuffer
		root.SetOut(&out)
		root.SetErr(&errOut)
		root.SetArgs(tc.args)
		err := root.ExecuteContext(context.Background())
		if err == nil || err.Error() != tc.want {
			t.Errorf("%v: err = %v, want %q", tc.args, err, tc.want)
		}
		if out.String() != "" {
			t.Errorf("%v: stdout = %q", tc.args, out.String())
		}
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("%d requests reached the API", n)
	}
}
