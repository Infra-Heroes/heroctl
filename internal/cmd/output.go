package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
)

// The shared mechanism behind --json.
//
// --json is one persistent flag on the root command. A command opts in by
// carrying the annotationJSON annotation (markJSON); a command that never can is an
// exception (markNoJSON). A command that is neither refuses the flag before it does
// anything, so a caller never gets text where it asked for JSON. A test walks the
// command tree and requires every runnable command to be one or the other.
//
// In JSON mode a command writes exactly one JSON value to stdout (writeJSON).
// Everything a person would read while it runs (progress, prompts, warnings,
// diagnostics) goes to stderr (progressOut). On failure the error is still
// printed on stderr and the exit status is 1; when the command already has a
// result (it submitted something, or a wait ran) the result is written first,
// with an "error" field, so that a caller can pick up from the IDs in it. When it
// fails before it has a result, stdout stays empty.

// annotationJSON marks a command that supports --json.
const annotationJSON = "heroctl/json"

// annotationNoJSON marks a command that never supports --json, and holds the
// reason: it cannot produce one JSON result.
const annotationNoJSON = "heroctl/json-exception"

// jsonFlagUsage is the help of the root's --json flag.
const jsonFlagUsage = "Print one JSON result on stdout; progress and prompts go to stderr (not on the commands listed in heroctl --help)"

// jsonFailureHelp is the sentence every command with --json repeats in its help.
const jsonFailureHelp = `Progress, prompts and diagnostics go to stderr, and nothing is ever asked: where a
command needs a confirmation, give --yes. Field names are snake_case, IDs are full IDs,
a value that is not known is null. On failure the exit status is 1 and the error is on
stderr; if a result already existed (something was submitted, or a wait ran) it is still
written, with an "error" field, otherwise stdout is empty.`

// addJSONFlag registers --json on the root command.
func addJSONFlag(root *cobra.Command) {
	root.PersistentFlags().Bool("json", false, jsonFlagUsage)
}

// markJSON declares that cmd supports --json.
func markJSON(cmd *cobra.Command) *cobra.Command {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[annotationJSON] = "true"
	return cmd
}

// supportsJSON reports whether cmd declared that it supports --json.
func supportsJSON(cmd *cobra.Command) bool {
	return cmd.Annotations[annotationJSON] == "true"
}

// jsonMode reports whether --json was given to cmd.
func jsonMode(cmd *cobra.Command) bool {
	on, err := cmd.Flags().GetBool("json")
	return err == nil && on
}

// markNoJSON declares that cmd never supports --json, for the reason given (the
// text after "because it": it starts the TUI, it is interactive, ...).
func markNoJSON(cmd *cobra.Command, reason string) *cobra.Command {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[annotationNoJSON] = reason
	return cmd
}

// jsonException is the reason cmd never supports --json, or "" if it is not an
// exception.
func jsonException(cmd *cobra.Command) string {
	return cmd.Annotations[annotationNoJSON]
}

// checkJSONSupported is the guard of the root's PersistentPreRunE: --json on a
// command that does not support it is an error, before anything else happens.
func checkJSONSupported(cmd *cobra.Command) error {
	if !jsonMode(cmd) || supportsJSON(cmd) {
		return nil
	}
	if reason := jsonException(cmd); reason != "" {
		return fmt.Errorf("%s does not support --json: %s", cmd.CommandPath(), reason)
	}
	// Every command is marked or an exception (a test checks the tree); this guards a
	// command that is added without either.
	return fmt.Errorf("%s does not support --json yet", cmd.CommandPath())
}

// The commands that never support --json, with the reason each gives. They are
// marked on the tree by applyJSONExceptions and listed in the root's help.
const (
	reasonTUI         = "it starts the interactive TUI"
	reasonSession     = "it opens an interactive session"
	reasonRunsCommand = "it prints the output of the command it runs"
	reasonLogs        = "it passes the app's log lines through as they come"
	reasonLogin       = "it is interactive"
	reasonMCP         = "it speaks the MCP protocol on stdin and stdout"
)

// rootName is how the help names the root command, which "heroctl" alone on the
// command line starts as the TUI.
const rootName = "heroctl (without a command)"

// jsonExceptions groups the permanent exceptions by reason. A path is the full
// command path.
var jsonExceptions = []struct {
	paths  []string
	reason string
}{
	{[]string{"heroctl", "heroctl tui"}, reasonTUI},
	{[]string{"heroctl console", "heroctl sandbox console"}, reasonSession},
	{[]string{"heroctl exec", "heroctl sandbox exec"}, reasonRunsCommand},
	{[]string{"heroctl logs"}, reasonLogs},
	{[]string{"heroctl login", "heroctl signup"}, reasonLogin},
	{[]string{"heroctl mcp"}, reasonMCP},
}

// applyJSONExceptions marks the exceptions on the tree under root.
func applyJSONExceptions(root *cobra.Command) {
	for _, g := range jsonExceptions {
		for _, path := range g.paths {
			if c := commandByPath(root, path); c != nil {
				markNoJSON(c, g.reason)
			}
		}
	}
}

// commandByPath finds the command with the full path (root name included).
func commandByPath(root *cobra.Command, path string) *cobra.Command {
	if root.CommandPath() == path {
		return root
	}
	for _, sub := range root.Commands() {
		if c := commandByPath(sub, path); c != nil {
			return c
		}
	}
	return nil
}

// jsonHelp is the paragraph of the root's help about --json: what it does and
// which commands never support it.
func jsonHelp() string {
	var b strings.Builder
	b.WriteString("With --json a command prints one JSON result on stdout for automation; progress and\n")
	b.WriteString("prompts go to stderr. Every command supports it except these, which reject --json with an\n")
	b.WriteString("error:\n\n")
	for _, g := range jsonExceptions {
		names := make([]string, len(g.paths))
		for i, p := range g.paths {
			names[i] = strings.TrimPrefix(p, "heroctl ")
			if p == "heroctl" {
				names[i] = rootName
			}
		}
		fmt.Fprintf(&b, "  %s: %s\n", strings.Join(names, ", "), g.reason)
	}
	return b.String()
}

// progressOut is where a command writes what a person reads while it runs:
// stdout normally, stderr in JSON mode, which keeps stdout for the result.
func progressOut(cmd *cobra.Command) io.Writer {
	if jsonMode(cmd) {
		return cmd.ErrOrStderr()
	}
	return cmd.OutOrStdout()
}

// writeJSON writes v as the one JSON result of the command.
func writeJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// strOrNil is the JSON value of a string the API may not have reported: null for
// an empty one.
func strOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
