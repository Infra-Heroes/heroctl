package cmd

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

// The shared mechanism behind --json.
//
// --json is one persistent flag on the root command. A command opts in by
// carrying the annotationJSON annotation (markJSON); every other command
// refuses the flag before it does anything, so a caller never gets text where it
// asked for JSON. A test can walk the command tree and read supportsJSON.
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

// jsonFlagUsage is the help of the root's --json flag.
const jsonFlagUsage = "Print one JSON result on stdout; progress and prompts go to stderr (supported commands only)"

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

// checkJSONSupported is the guard of the root's PersistentPreRunE: --json on a
// command that does not support it is an error, before anything else happens.
func checkJSONSupported(cmd *cobra.Command) error {
	if jsonMode(cmd) && !supportsJSON(cmd) {
		return fmt.Errorf("%s does not support --json yet", cmd.CommandPath())
	}
	return nil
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
