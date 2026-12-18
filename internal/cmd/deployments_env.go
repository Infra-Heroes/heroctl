package cmd

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

func deploymentsEnvCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "env",
		Short: "Show or change the environment variables of a deployment",
		Long: `Variables are normally set in hero.toml and applied by a deploy. These commands
change them on a deployment that is already running, which redeploys it with the
new environment.

  heroctl deployments env list my-app --project my-project
  heroctl deployments env set my-app LOG_LEVEL=debug API_URL=https://x.example --project my-project
  heroctl deployments env set my-app DB_PASSWORD=secret:DB_PASSWORD --project my-project
  heroctl deployments env unset my-app LOG_LEVEL --project my-project

A value of the form secret:NAME is replaced by the project secret NAME at deploy
time (see: heroctl secrets). Values are shown as they were set, so secrets appear
as their reference and never as the secret itself.`,
	}
	cmd.AddCommand(envListCmd(deps), envSetCmd(deps), envUnsetCmd(deps))
	return cmd
}

func envListCmd(deps *Deps) *cobra.Command {
	var projectName string
	cmd := &cobra.Command{
		Use:   "list <app>",
		Short: "List the environment variables of a deployment",
		Long: longWithJSON("List the environment variables of a deployment.",
			`an array (empty: []) of {key, value}, sorted by key. This is the one result that
holds values, exactly as the API returns them: plain values, secret:NAME references
or *** (a deployment that predates stored references).`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			d, err := deps.Client.GetDeployment(ctx, project.ID, args[0])
			if err != nil {
				return fmt.Errorf("get deployment: %w", err)
			}
			if jsonMode(cmd) {
				vars := make([]envVarJSON, 0, len(d.Env))
				for _, k := range sortedKeys(d.Env) {
					vars = append(vars, envVarJSON{Key: k, Value: d.Env[k]})
				}
				return writeJSON(cmd, vars)
			}
			out := cmd.OutOrStdout()
			if len(d.Env) == 0 {
				_, _ = fmt.Fprintf(out, "%s has no environment variables.\n", args[0])
				return nil
			}
			for _, k := range sortedKeys(d.Env) {
				_, _ = fmt.Fprintf(out, "%s=%s\n", k, d.Env[k])
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	return markJSON(cmd)
}

func envSetCmd(deps *Deps) *cobra.Command {
	var projectName string
	cmd := &cobra.Command{
		Use:   "set <app> KEY=VALUE...",
		Short: "Set one or more environment variables; the deployment is redeployed",
		Long:  longWithJSON("Set one or more environment variables; the deployment is redeployed.", envChangedHelp),
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			changes, err := parsePairs(args[1:])
			if err != nil {
				return err
			}
			return changeEnv(cmd, deps, projectName, args[0], sortedKeys(changes), func(env map[string]string) error {
				for k, v := range changes {
					env[k] = v
				}
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	return markJSON(cmd)
}

func envUnsetCmd(deps *Deps) *cobra.Command {
	var projectName string
	cmd := &cobra.Command{
		Use:   "unset <app> KEY...",
		Short: "Remove one or more environment variables; the deployment is redeployed",
		Long:  longWithJSON("Remove one or more environment variables; the deployment is redeployed.", envChangedHelp),
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return changeEnv(cmd, deps, projectName, args[0], sortedStrings(args[1:]), func(env map[string]string) error {
				for _, k := range args[1:] {
					if _, ok := env[k]; !ok {
						return fmt.Errorf("%s has no variable %q", args[0], k)
					}
					delete(env, k)
				}
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	return markJSON(cmd)
}

// envChangedHelp is the help of the result of env set and env unset.
const envChangedHelp = `one object: app_name, project, changed_keys (the keys given, sorted),
variable_count (how many variables the deployment has now), redeploying (true). Never
a value.`

// changeEnv reads the environment as it was set, lets change edit it and sends
// the whole of it back: the API replaces the environment, it does not merge.
// changedKeys are the keys the command was given, for its JSON result.
func changeEnv(cmd *cobra.Command, deps *Deps, projectName, app string, changedKeys []string, change func(map[string]string) error) error {
	ctx := cmd.Context()
	project, err := resolveProject(ctx, deps, projectName)
	if err != nil {
		return err
	}
	d, err := deps.Client.GetDeployment(ctx, project.ID, app)
	if err != nil {
		return fmt.Errorf("get deployment: %w", err)
	}
	env := make(map[string]string, len(d.Env))
	for k, v := range d.Env {
		// Writing a mask back would turn every one of these into the literal
		// text ***. Better to refuse than to break an app quietly.
		if v == maskedValue {
			return fmt.Errorf("%s was deployed before its variables were kept as set, so their values cannot be read back; "+
				"redeploy it once with heroctl deploy and try again", app)
		}
		env[k] = v
	}
	if err := change(env); err != nil {
		return err
	}
	if err := validateEnv(env); err != nil {
		return err
	}
	if err := deps.Client.SetDeploymentEnv(ctx, project.ID, app, env); err != nil {
		return fmt.Errorf("set environment: %w", err)
	}
	if jsonMode(cmd) {
		return writeJSON(cmd, envChangedJSON{
			AppName: app, Project: projectName, ChangedKeys: changedKeys, VariableCount: len(env), Redeploying: true,
		})
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Environment of %q updated (%d variable(s)); it is being redeployed.\n", app, len(env))
	return nil
}

// parsePairs reads KEY=VALUE arguments. The value may itself contain = and may be empty.
func parsePairs(args []string) (map[string]string, error) {
	out := make(map[string]string, len(args))
	for _, a := range args {
		k, v, ok := strings.Cut(a, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("%q is not KEY=VALUE", a)
		}
		out[k] = v
	}
	return out, nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
