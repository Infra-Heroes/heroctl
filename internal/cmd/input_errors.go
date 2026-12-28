package cmd

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// What a person typed was wrong: these errors name the thing that is missing or
// not known, and what to type instead.

var (
	argumentCount = regexp.MustCompile(`^(accepts|requires at least|accepts at most|accepts between) (\d+) (?:and \d+ )?arg\(s\)`)
	missingFlags  = regexp.MustCompile(`^required flag\(s\) (.+) not set$`)
	quoted        = regexp.MustCompile(`"([^"]+)"`)
	unknownApp    = regexp.MustCompile(`no (?:active )?deployment found for app "`)
)

// argumentProblem words what is wrong with the arguments of cmd. Cobra's own
// "accepts 1 arg(s), received 0" does not say which one it wants.
func argumentProblem(cmd *cobra.Command, args []string, err error) error {
	if strings.HasPrefix(err.Error(), "unknown command") { // cobra.NoArgs
		return fmt.Errorf("%s takes no arguments, got %q", cmd.CommandPath(), strings.Join(args, " "))
	}
	m := argumentCount.FindStringSubmatch(err.Error())
	if m == nil {
		return err
	}
	least, _ := strconv.Atoi(m[2])
	names := positional(cmd.Use)
	switch {
	case len(args) < least && least <= len(names):
		return fmt.Errorf("missing %s", strings.Join(names[len(args):least], " and "))
	case len(args) > least && (m[1] == "accepts" || m[1] == "accepts at most"):
		return fmt.Errorf("too many arguments: did not expect %q", strings.Join(args[least:], " "))
	}
	return err
}

// positional is the arguments a usage line names before its flags and options:
// "set-role <id> <admin|member>" has two.
func positional(use string) []string {
	var names []string
	for _, word := range strings.Fields(use)[1:] {
		if strings.HasPrefix(word, "-") || strings.HasPrefix(word, "[") {
			break
		}
		names = append(names, word)
	}
	return names
}

// flagProblem adds the flags somebody may have meant to an unknown-flag error.
func flagProblem(cmd *cobra.Command, err error) error {
	var unknown *pflag.NotExistError
	if !errors.As(err, &unknown) {
		return fmt.Errorf("%w\n\nSee: %s --help", err, cmd.CommandPath())
	}
	var near []string
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if !f.Hidden && alike(unknown.GetSpecifiedName(), f.Name) {
			near = append(near, "--"+f.Name)
		}
	})
	if len(near) == 0 {
		return fmt.Errorf("%w\n\nSee the flags of this command with: %s --help", err, cmd.CommandPath())
	}
	return fmt.Errorf("%w\n\nDid you mean this?\n\t%s", err, strings.Join(near, "\n\t"))
}

// alike reports whether two names are one or two typos apart, or one is the
// beginning of the other ("memory" and "memory-mb").
func alike(typed, name string) bool {
	if len(typed) >= 3 && (strings.HasPrefix(name, typed) || strings.HasPrefix(typed, name)) {
		return true
	}
	limit := 2
	if len(typed) <= 3 {
		limit = 1
	}
	return editDistance(typed, name) <= limit
}

// editDistance is the number of letters to insert, delete or replace.
func editDistance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(a); i++ {
		diagonal := row[0]
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			diagonal, row[j] = row[j], min(row[j]+1, row[j-1]+1, diagonal+cost)
		}
	}
	return row[len(b)]
}

// requiredFlagProblem says which flags are missing and, for the project, where
// its name comes from and how not to type it every time.
func requiredFlagProblem(err error) error {
	m := missingFlags.FindStringSubmatch(err.Error())
	if m == nil {
		return err
	}
	var flags []string
	for _, f := range quoted.FindAllStringSubmatch(m[1], -1) {
		flags = append(flags, "--"+f[1])
	}
	msg := "missing " + strings.Join(flags, " and ")
	if slices.Contains(flags, "--project") {
		msg += "\n\nSee your projects with:   heroctl projects list" +
			"\nSet a default project:    heroctl workspace set NAME --project PROJECT"
	}
	return errors.New(msg)
}

// checkSubcommand refuses a word no command of a group has. Cobra does so for the
// first word only: "deployments lst" printed the help and exited 0, which a
// script takes for success.
func checkSubcommand(root *cobra.Command, args []string) error {
	group, rest, err := root.Find(args)
	if err != nil || group == root || group.Runnable() || !group.HasSubCommands() {
		return nil // Cobra has its own answer for these.
	}
	if len(rest) == 0 || strings.HasPrefix(rest[0], "-") || rest[0] == "help" {
		return nil
	}
	var near []string
	for _, sub := range group.Commands() {
		if sub.IsAvailableCommand() && alike(rest[0], sub.Name()) {
			near = append(near, sub.CommandPath())
		}
	}
	err = fmt.Errorf("unknown command %q for %q", rest[0], group.CommandPath())
	if len(near) == 0 {
		return fmt.Errorf("%w\n\nSee its commands with: %s --help", err, group.CommandPath())
	}
	return fmt.Errorf("%w\n\nDid you mean this?\n\t%s", err, strings.Join(near, "\n\t"))
}

// askForProject is what a plain member can do about a project they do not see.
const askForProject = "Only an owner or admin can create a project or give you access to one"

// projectNotFound names the project that was probably meant, or the ones there
// are. mayCreate is false for a plain member, who is not told to create one.
func projectNotFound(name string, existing []string, mayCreate bool) error {
	create, none := "Create it with: heroctl projects create "+name, "you have no projects yet"
	if !mayCreate {
		create, none = askForProject, "you have no access to any project yet"
	}
	var near []string
	for _, p := range existing {
		if alike(name, p) {
			near = append(near, p)
		}
	}
	sort.Strings(existing)
	switch {
	case len(near) > 0:
		return fmt.Errorf("project %q not found. Did you mean %s? %s", name, strings.Join(near, " or "), create)
	case len(existing) == 0:
		return fmt.Errorf("project %q not found: %s. %s", name, none, create)
	case len(existing) <= 8:
		return fmt.Errorf("project %q not found. Your projects: %s. %s", name, strings.Join(existing, ", "), create)
	}
	return fmt.Errorf("project %q not found. See your projects with: heroctl projects list. %s", name, create)
}
