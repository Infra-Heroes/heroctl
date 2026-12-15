package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

func consoleAccessCmd(deps *Deps) *cobra.Command {
	var project string
	c := &cobra.Command{
		Use:   "console-access <app> on|off --project <project>",
		Short: "Allow or forbid console and exec in an app",
		Long: longWithJSON(`Turn console and exec access to an app on or off. While it is off, "heroctl
console" and "heroctl exec" are refused for this app. Needs the editor role.`,
			"one object: app_name, project, exec_enabled (the new setting)."),
		Args:      cobra.ExactArgs(2),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			var on bool
			switch args[1] {
			case "on":
				on = true
			case "off":
			default:
				return fmt.Errorf("say on or off, not %q", args[1])
			}
			p, err := resolveProject(cmd.Context(), deps, project)
			if err != nil {
				return err
			}
			if err := deps.Client.SetExecEnabled(cmd.Context(), p.ID, args[0], on); err != nil {
				return fmt.Errorf("console access: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, consoleAccessJSON{AppName: args[0], Project: project, ExecEnabled: on})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Console access for %s is %s.\n", args[0], args[1])
			return nil
		},
	}
	c.Flags().StringVar(&project, "project", "", "Project name (required)")
	_ = c.MarkFlagRequired("project")
	return markJSON(c)
}
