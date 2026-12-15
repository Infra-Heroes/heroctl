package cmd

import (
	"sort"
	"strings"
)

// Helpers shared by the --json results of the app-facing command groups
// (deployments, volumes, db, domains, jobs, network, preview, secrets, sandbox).

// jsonResultHelp is the paragraph of a command's help that names what --json
// prints, followed by the rules every command with --json shares.
func jsonResultHelp(result string) string {
	return "With --json it prints " + result + "\n\n" + jsonFailureHelp
}

// longWithJSON is the help text long with jsonResultHelp appended.
func longWithJSON(long, result string) string {
	return strings.TrimRight(long, "\n") + "\n\n" + jsonResultHelp(result)
}

// firstNonEmpty is the first of its arguments that is not empty.
func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// sortedStrings is a sorted copy of ss; never nil, so that it encodes as [].
func sortedStrings(ss []string) []string {
	out := append([]string{}, ss...)
	sort.Strings(out)
	return out
}
