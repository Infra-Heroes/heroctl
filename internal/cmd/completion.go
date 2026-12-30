package cmd

import (
	"context"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// completionTimeout bounds what one press of TAB may wait for the API.
const completionTimeout = 3 * time.Second

// What an argument names, for the completion of its values.
type completionKind int

const (
	completeNothing completionKind = iota
	completeApps
	completeProjects
)

// registerCompletions gives every --project flag and every argument that names an app
// or a project its values from the API. It reads them from the commands' usage lines, so
// a new command gets them without further work.
func registerCompletions(cmd *cobra.Command, deps *Deps) {
	for _, sub := range cmd.Commands() {
		registerCompletions(sub, deps)
	}
	if cmd.Flags().Lookup("project") != nil {
		kind := completeProjects
		if projectNameFlag(cmd) == nil {
			kind = completeNothing // it does not take a name
		}
		_ = cmd.RegisterFlagCompletionFunc("project", func(cmd *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
			return completeNames(cmd, deps, kind, prefix)
		})
	}
	kinds := argumentKinds(cmd)
	if len(kinds) == 0 || cmd.ValidArgsFunction != nil {
		return
	}
	cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
		if len(args) >= len(kinds) {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return completeNames(cmd, deps, kinds[len(args)], prefix)
	}
}

// argumentKinds reads what the arguments of cmd name; nil when none is known.
func argumentKinds(cmd *cobra.Command) []completionKind {
	var kinds []completionKind
	known := false
	for _, field := range strings.Fields(cmd.Use)[1:] {
		if !strings.HasPrefix(field, "<") {
			break
		}
		k := completeNothing
		switch {
		case field == "<app>":
			k = completeApps
		case field == "<project>" || field == "<project-name>":
			k = completeProjects
		case field == "<name>" && cmd.Name() != "create" && cmd.HasParent():
			switch cmd.Parent().Name() {
			case "sandbox":
				k = completeApps
			case "projects":
				k = completeProjects
			}
		}
		known = known || k != completeNothing
		kinds = append(kinds, k)
	}
	if !known {
		return nil
	}
	return kinds
}

// completeNames lists the names that start with prefix. It never fails out loud: without
// a login, a project or an answer in time there is nothing to suggest.
func completeNames(cmd *cobra.Command, deps *Deps, kind completionKind, prefix string) ([]string, cobra.ShellCompDirective) {
	const none = cobra.ShellCompDirectiveNoFileComp
	if kind == completeNothing {
		return nil, none
	}
	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, completionTimeout)
	defer cancel()
	cmd.SetContext(ctx)
	if err := deps.ensureClient(cmd); err != nil {
		return nil, none
	}
	var names []string
	add := func(name, about string) {
		if strings.HasPrefix(name, prefix) {
			names = append(names, name+"\t"+about)
		}
	}
	if kind == completeProjects {
		projects, err := deps.Client.ListProjects(ctx)
		if err != nil {
			return nil, none
		}
		for _, p := range projects {
			add(p.Name, "project")
		}
		return names, none
	}
	flag := cmd.Flags().Lookup("project")
	if flag == nil || flag.Value.String() == "" {
		return cobra.AppendActiveHelp(nil, "give --project first to complete the name of an app"), none
	}
	project, err := resolveProject(ctx, deps, flag.Value.String())
	if err != nil {
		return nil, none
	}
	apps, err := deps.Client.ListApps(ctx, project.ID)
	if err != nil {
		return nil, none
	}
	for _, a := range apps {
		add(a.AppName, a.Status)
	}
	return names, none
}
