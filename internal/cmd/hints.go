package cmd

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
)

// showUsageOnWrongArgs makes a command that got the wrong arguments name the
// ones it takes: "accepts 1 arg(s), received 0" alone does not say which.
func showUsageOnWrongArgs(cmd *cobra.Command) {
	for _, sub := range cmd.Commands() {
		showUsageOnWrongArgs(sub)
	}
	check := cmd.Args
	if check == nil {
		return
	}
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if err := check(cmd, args); err != nil {
			return fmt.Errorf("%w\n\nUsage:\n  %s", argumentProblem(cmd, args, err), cmd.UseLine())
		}
		return nil
	}
}

var unknownCommand = regexp.MustCompile(`^unknown command "([^"]+)" for "heroctl"`)

// otherNames are words people try that no command here is called.
var otherNames = map[string]string{
	"apps":   "heroctl deployments list",
	"ls":     "heroctl deployments list",
	"ps":     "heroctl status",
	"rm":     "heroctl deployments delete",
	"scale":  "heroctl deployments update",
	"shell":  "heroctl console",
	"ssh":    "heroctl console",
	"whoami": "heroctl orgs",
}

// withHint adds the command somebody probably meant to an unknown-command
// error: the same word one level down ("env" is "deployments env"), or the name
// it has here. Cobra itself only suggests names spelled alike.
func withHint(root *cobra.Command, err error) error {
	err = requiredFlagProblem(err)
	if unknownApp.MatchString(err.Error()) {
		return fmt.Errorf("%w\n\nSee the apps of a project with: heroctl deployments list --project PROJECT", err)
	}
	m := unknownCommand.FindStringSubmatch(err.Error())
	if m == nil || strings.Contains(err.Error(), "Did you mean") {
		return err
	}
	var found []string
	for _, group := range root.Commands() {
		for _, sub := range group.Commands() {
			if sub.Name() == m[1] && sub.IsAvailableCommand() {
				found = append(found, sub.CommandPath())
			}
		}
	}
	// Apps come first: they are what most words are about.
	for i, path := range found {
		if strings.HasPrefix(path, "heroctl deployments ") {
			found[0], found[i] = found[i], found[0]
		}
	}
	if other, ok := otherNames[m[1]]; ok {
		found = []string{other}
	}
	if len(found) == 0 {
		return fmt.Errorf("%w\n\nSee all commands with: heroctl --help", err)
	}
	return fmt.Errorf("%w\n\nDid you mean this?\n\t%s", err, strings.Join(found[:min(len(found), 3)], "\n\t"))
}
