package cmd

import (
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func secretsCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "secrets",
		Short: "Manage secrets for a project",
	}

	cmd.AddCommand(
		secretsSetCmd(deps),
		secretsListCmd(deps),
		secretsDeleteCmd(deps),
	)

	return cmd
}

func secretsSetCmd(deps *Deps) *cobra.Command {
	var projectName string

	cmd := &cobra.Command{
		Use:   "set <key>",
		Short: "Set a secret (asked for hidden on a terminal, or read from a pipe)",
		Long: longWithJSON(`Set a secret of a project. The value is asked for with the input hidden on a terminal,
or read from stdin when it is a pipe or a file: printf %s "$VALUE" | heroctl secrets set KEY`,
			"one object: key, project, set (true). Never the value. The hidden prompt, if any, goes to stderr."),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			key := args[0]

			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}

			value, err := readSecretValue(os.Stdin, cmd.InOrStdin(), key)
			if err != nil {
				return err
			}

			if err := deps.Client.SetSecret(ctx, project.ID, key, value); err != nil {
				return fmt.Errorf("set secret: %w", err)
			}

			if jsonMode(cmd) {
				return writeJSON(cmd, secretSetJSON{Key: key, Project: projectName, Set: true})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Secret %q set.\n", key)
			return nil
		},
	}

	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")

	return markJSON(cmd)
}

// secretSetJSON, secretRowJSON and secretDeletedJSON are the JSON results of the
// secrets commands. None of them holds a value: the API never returns one.
type secretSetJSON struct {
	Key     string `json:"key"`
	Project string `json:"project"`
	Set     bool   `json:"set"`
}

type secretRowJSON struct {
	SecretID  string  `json:"secret_id"`
	Key       string  `json:"key"`
	CreatedAt *string `json:"created_at"`
}

type secretDeletedJSON struct {
	Key     string `json:"key"`
	Project string `json:"project"`
	Deleted bool   `json:"deleted"`
	// TrashUntil is until when it can be restored; null when it was final.
	TrashUntil *string `json:"trash_until"`
}

func secretsListCmd(deps *Deps) *cobra.Command {
	var projectName string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List secret keys for a project (values are never shown)",
		Long: longWithJSON("List secret keys for a project (values are never shown).",
			"an array (empty: []), one object per secret: secret_id, key, created_at. No values."),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}

			secrets, err := deps.Client.ListSecrets(ctx, project.ID)
			if err != nil {
				return fmt.Errorf("list secrets: %w", err)
			}

			if jsonMode(cmd) {
				rows := make([]secretRowJSON, 0, len(secrets))
				for _, s := range secrets {
					rows = append(rows, secretRowJSON{SecretID: s.ID, Key: s.Key, CreatedAt: strOrNil(s.CreatedAt)})
				}
				return writeJSON(cmd, rows)
			}

			if len(secrets) == 0 {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "No secrets. Set one with: heroctl secrets set <key> --project %s\n", projectName)
				return nil
			}

			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "KEY\tCREATED")
			for _, s := range secrets {
				_, _ = fmt.Fprintf(w, "%s\t%s\n", s.Key, s.CreatedAt)
			}
			return w.Flush()
		},
	}

	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")

	return markJSON(cmd)
}

func secretsDeleteCmd(deps *Deps) *cobra.Command {
	var projectName string
	var yes func() bool
	var permanent *bool

	cmd := &cobra.Command{
		Use:   "delete <key>",
		Short: "Delete a secret from a project",
		Long: longWithJSON("Deletes a secret of a project. Apps that run keep its value until their next start.\n"+trashHelp(trashTime)+"\n\n"+confirmHelp("the secret"),
			"one object: key, project, deleted (true), trash_until (null when it was final)."),
		Example: `  heroctl secrets delete DATABASE_URL --project shop
  heroctl secrets delete DATABASE_URL --project shop --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			key := args[0]
			retry := fmt.Sprintf("heroctl secrets delete %s --project %s%s", key, projectName, deleteFlags(*permanent))
			noTerminal := fmt.Errorf("deleting secret %q in project %q needs confirmation and there is no terminal to ask on; to delete it, run: %s", key, projectName, retry)
			if err := confirmRefusal(cmd, yes(), noTerminal, retry); err != nil {
				return err
			}

			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}

			ok, err := confirmDestructiveWith(cmd, yes(), fmt.Sprintf("Delete secret %q in project %q? %s", key, projectName, undoHint(*permanent, trashTime)), noTerminal, retry)
			if err != nil || !ok {
				return err
			}
			until, err := deps.Client.RemoveSecret(ctx, project.ID, key, *permanent)
			if err != nil {
				return fmt.Errorf("delete secret: %w", err)
			}

			if jsonMode(cmd) {
				return writeJSON(cmd, secretDeletedJSON{Key: key, Project: projectName, Deleted: true, TrashUntil: timeOrNil(until)})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Secret %q deleted.\n%s", key, restoreHint(until, key, projectName))
			return nil
		},
	}

	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	yes = yesFlag(cmd, false)
	permanent = permanentFlag(cmd)

	return markJSON(cmd)
}

// readSecretValue reads a secret's value. On a terminal it asks, with the input hidden.
// From a pipe or a file (a script, CI) it reads what is sent, so a secret can be set
// without a person at the keyboard: `printf %s "$VALUE" | heroctl secrets set KEY`.
// One trailing newline is dropped, because that is what echo and a text file add and
// not what anybody means to store.
func readSecretValue(stdin *os.File, in io.Reader, key string) (string, error) {
	var value string
	if term.IsTerminal(int(stdin.Fd())) { // #nosec G115 -- a file descriptor always fits in an int
		_, _ = fmt.Fprintf(os.Stderr, "Enter value for %q (input hidden): ", key)
		b, err := term.ReadPassword(int(stdin.Fd())) // #nosec G115 -- as above
		_, _ = fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", fmt.Errorf("read secret value: %w", err)
		}
		value = string(b)
	} else {
		b, err := io.ReadAll(io.LimitReader(in, 1<<20))
		if err != nil {
			return "", fmt.Errorf("read secret value: %w", err)
		}
		value = strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	}
	if value == "" {
		return "", fmt.Errorf("secret value must not be empty")
	}
	return value, nil
}
