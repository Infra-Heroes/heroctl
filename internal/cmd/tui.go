package cmd

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/muesli/termenv"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/tui"
	"github.com/Infra-Heroes/heroctl/internal/workspace"
)

// interactive reports whether heroctl talks to a person: stdin and stdout are
// both terminals. Scripts, pipes and MCP clients keep the plain help.
var interactive = func() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) // #nosec G115 -- a file descriptor always fits in an int
}

// runTUI starts the TUI; a variable so tests can replace it.
var runTUI = tui.Run

// pauseScript runs heroctl with the palette's arguments ("$0" "$@", never
// parsed by the shell) and waits for enter, so the output stays readable.
// It ends with the command's own exit status, not read's, so that the TUI shows a
// failed command as failed.
const pauseScript = `"$0" "$@"; s=$?; printf '\n[exit %s] press enter to return ' "$s"; read _; exit $s`

// pauseOnErrorScript is pauseScript for interactive commands: it waits only
// when the command failed, so its error stays on screen.
// It keeps the command's exit status, too.
const pauseOnErrorScript = `"$0" "$@" || { s=$?; printf '\npress enter to return '; read _; exit $s; }`

func tuiOptions(root *cobra.Command, deps *Deps) tui.Options {
	self, err := os.Executable()
	if err != nil {
		self = os.Args[0]
	}
	sh := func(script string, args ...string) *exec.Cmd {
		c := exec.CommandContext(context.Background(), "/bin/sh", append([]string{"-c", script, self}, args...)...) // #nosec G204 G702 -- fixed script; the arguments reach heroctl as "$@", the shell never parses them
		c.Env = childEnv(root, deps)
		return c
	}
	return tui.Options{
		Commands: paletteCommands(root),
		Run:      func(args []string) *exec.Cmd { return sh(pauseScript, args...) },
		Console: func(project, app, kind string) *exec.Cmd {
			if kind == "sandbox" {
				return sh(pauseOnErrorScript, "sandbox", "console", app, "--project", project)
			}
			return sh(pauseOnErrorScript, "console", app, "--project", project)
		},
		SwitchOrg: func(o client.MyOrg) error {
			if err := saveWorkspaceOrg(root, o); err != nil {
				return err
			}
			deps.Client.SetOrg(o.ZitadelID)
			return nil
		},
		Capture: func(args []string) (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), captureTimeout)
			defer cancel()
			c := exec.CommandContext(ctx, self, args...) // #nosec G204 G702 -- our own binary; every argument is one argument, no shell
			c.Env = append(childEnv(root, deps), "NO_COLOR=1")
			out, err := c.CombinedOutput()
			return string(out), err
		},
		Tables:      tuiTables(deps.Client),
		History:     loadHistory(),
		SaveHistory: saveHistory,
		Copy:        copyText,
		Open:        openBrowser,
		Format:      formatMetric,
		Spark:       sparkline,
	}
}

// childEnv hands what the TUI was started with to the commands it runs: a
// --token travels as HERO_TOKEN (never as an argument other processes can
// read), --workspace as HERO_WORKSPACE.
func childEnv(root *cobra.Command, deps *Deps) []string {
	env := os.Environ()
	// The org the TUI is in, even after a switch, beats the HERO_ORG it was
	// started with.
	if deps != nil && deps.Client != nil && deps.Client.Org() != "" {
		env = append(env, "HERO_ORG="+deps.Client.Org())
	}
	if f := root.PersistentFlags().Lookup("token"); f != nil && f.Value.String() != "" {
		env = append(env, "HERO_TOKEN="+f.Value.String())
	}
	if f := root.PersistentFlags().Lookup("workspace"); f != nil && f.Value.String() != "" {
		env = append(env, "HERO_WORKSPACE="+f.Value.String())
	}
	return env
}

// paletteCommands lists every command a person can run from the TUI.
func paletteCommands(root *cobra.Command) []tui.Command {
	var out []tui.Command
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, sub := range c.Commands() {
			if sub.Hidden || skipInPalette[sub.Name()] {
				continue
			}
			if sub.Runnable() {
				var required []string
				sub.LocalFlags().VisitAll(func(f *pflag.Flag) {
					if _, ok := f.Annotations[cobra.BashCompOneRequiredFlag]; ok && f.Name != "project" {
						required = append(required, f.Name)
					}
				})
				out = append(out, tui.Command{
					Path:     strings.TrimPrefix(sub.CommandPath(), root.Name()+" "),
					Use:      sub.Use,
					Short:    sub.Short,
					Project:  sub.Flags().Lookup("project") != nil,
					Required: required,
				})
			}
			walk(sub)
		}
	}
	walk(root)
	return out
}

var skipInPalette = map[string]bool{"help": true, "completion": true, "tui": true}

// captureTimeout bounds a command view, so a hanging call cannot freeze it.
const captureTimeout = 60 * time.Second

// historyFile keeps the TUI's command lines between starts.
func historyFile() (string, error) {
	d, err := workspace.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "tui-history"), nil
}

func loadHistory() []string {
	p, err := historyFile()
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(p) // #nosec G304 -- path in the user's config directory
	if err != nil {
		return nil
	}
	return strings.FieldsFunc(string(data), func(r rune) bool { return r == '\n' })
}

// saveHistory writes the history; a failure only costs the history.
func saveHistory(lines []string) {
	p, err := historyFile()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return
	}
	_ = os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

// clipboardProgram takes the text on stdin on a Mac; a variable for tests.
var clipboardProgram = "pbcopy"

// copyText puts text on the clipboard: pbcopy on a Mac, else the terminal's
// OSC 52, which also works over ssh.
func copyText(text string) error {
	if runtime.GOOS == "darwin" {
		c := exec.CommandContext(context.Background(), clipboardProgram) // #nosec G204 -- fixed program
		c.Stdin = strings.NewReader(text)
		return c.Run()
	}
	termenv.Copy(text)
	return nil
}

// openBrowser shows url in the default browser.
func openBrowser(url string) error {
	prog := "xdg-open"
	if runtime.GOOS == "darwin" {
		prog = "open"
	}
	return exec.CommandContext(context.Background(), prog, url).Start() // #nosec G204 -- fixed program, the URL is one argument, no shell
}

func tuiCmd(deps *Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "tui",
		Short: "Browse projects, apps, logs, events and metrics interactively",
		Long: `Open the interactive terminal view. It is also what "heroctl" without a
command opens in a terminal.

Keys: arrows or j/k move, enter opens, esc goes back, / filters the list or the
logs, r reloads, : opens the palette with every heroctl command (filled in with
the open project and app). On an app: left/right, tab or 1-3 switch between
logs, events and metrics, up/down scroll, a toggles the auto refresh, R
restarts (after y), c opens a console, o opens the app in the browser. q quits.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTUI(deps.Client, tuiOptions(cmd.Root(), deps))
		},
	}
}
