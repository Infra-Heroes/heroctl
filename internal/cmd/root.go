// Package cmd defines all heroctl Cobra commands.
package cmd

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/auth"
	"github.com/Infra-Heroes/heroctl/internal/build"
	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/workspace"
)

// Deps holds the shared dependencies injected into each command via closure.
// It is populated by the root PersistentPreRunE before any subcommand runs.
type Deps struct {
	Token  *auth.Token
	Client *client.Client
	// ServerURL is the API address, set even for commands without a login.
	ServerURL string
}

// Execute is the entry point called from main.
func Execute() {
	if err := newRootCmd().Execute(); err != nil {
		var exit *ExitCodeError
		if errors.As(err, &exit) {
			os.Exit(exit.Code)
		}
		_, _ = fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	var deps Deps
	var tokenFlag string
	var approvalFlag string
	var workspaceFlag string
	var orgFlag string

	root := &cobra.Command{
		Use:   "heroctl",
		Short: "heroctl — CLI for the hero PaaS",
		// --version and -v print the same line as "heroctl version". Cobra
		// answers the flag before PersistentPreRunE, so it needs no login.
		Version:       build.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		// Without a command a person gets the TUI; scripts keep the help.
		RunE: func(cmd *cobra.Command, args []string) error {
			if !interactive() {
				return cmd.Help()
			}
			return runTUI(deps.Client, tuiOptions(cmd, &deps))
		},
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			// First of all: a command that cannot answer in JSON must not run
			// (nor ask for a login) when JSON was asked for.
			if err := checkJSONSupported(cmd); err != nil {
				return err
			}
			ws, err := activateWorkspace(cmd, workspaceFlag)
			if err != nil {
				return err
			}
			deps.ServerURL = build.ServerURL
			if ws.Server != "" {
				deps.ServerURL = ws.Server
			}
			if envURL := os.Getenv("HERO_API_URL"); envURL != "" {
				deps.ServerURL = envURL
			}
			if !needsAuth(cmd) {
				return nil
			}
			// The MCP server speaks JSON-RPC on stdio; it has get_* tools for this.
			if cmd.Name() != "mcp" {
				warnMaintenance(cmd.Context(), cmd.ErrOrStderr(), deps.ServerURL)
			}

			var tok *auth.Token
			// HERO_TOKEN lets an MCP client or CI hand over a token without
			// putting it on the command line, where every process can read it.
			if tokenFlag == "" {
				tokenFlag = os.Getenv("HERO_TOKEN")
			}
			if tokenFlag != "" {
				tok = &auth.Token{
					AccessToken: tokenFlag,
					TokenType:   "Bearer",
					Expiry:      time.Now().Add(365 * 24 * time.Hour),
				}
			} else {
				tok, err = auth.Load()
				if err != nil {
					return err
				}
			}
			deps.Token = tok
			deps.Client = client.New(deps.ServerURL, build.AuthDomain, build.ClientID, tok)
			if approvalFlag == "" {
				approvalFlag = os.Getenv("HERO_APPROVAL")
			}
			deps.Client.SetApproval(approvalFlag)
			return selectOrg(cmd.Context(), deps.Client, orgFlag, ws.Org)
		},
	}

	root.AddCommand(
		balanceCmd(&deps),
		pricingCmd(&deps),
		billingCmd(&deps),
		budgetCmd(&deps),
		estimateCmd(&deps),
		loginCmd(),
		signupCmd(),
		orgsCmd(&deps),
		projectsCmd(&deps),
		deploymentsCmd(&deps),
		appExecCmd(&deps),
		appConsoleCmd(&deps),
		sandboxCmd(&deps),
		membersCmd(&deps),
		auditCmd(&deps),
		notificationsCmd(&deps),
		acceptInviteCmd(&deps),

		deployCmd(&deps),
		previewCmd(&deps),
		jobsCmd(&deps),
		ciCmd(&deps),
		logsCmd(&deps),
		volumesCmd(&deps),
		dbCmd(&deps),
		domainsCmd(&deps),
		networkCmd(&deps),
		secretsCmd(&deps),
		tokensCmd(&deps),
		agentsCmd(&deps),
		approvalsCmd(&deps),
		mcpCmd(&deps),
		teamsCmd(&deps),
		tuiCmd(&deps),
		versionCmd(),
		validateCmd(),
		initCmd(&deps),
		workspaceCmd(),
	)

	root.PersistentFlags().StringVar(&tokenFlag, "token", "", "Authenticate using a personal access token (or set HERO_TOKEN)")
	root.PersistentFlags().StringVar(&approvalFlag, "approval", "", "Send this approval id with the request, after a person approved it (or set HERO_APPROVAL)")
	root.PersistentFlags().StringVar(&orgFlag, "org", "", "Organisation to act in, by name or id, when you belong to several (or set HERO_ORG)")
	root.PersistentFlags().StringVar(&workspaceFlag, "workspace", "", "Workspace to use for this command (default: HERO_WORKSPACE, then the active one)")

	addJSONFlag(root)
	applyJSONExceptions(root)
	root.Long = root.Short + "\n\n" + jsonHelp()

	root.SetVersionTemplate("heroctl {{.Version}}\n")
	return root
}

// commandsWithoutAuth lists commands that must work without a stored token.
// Alongside the obvious ones, this covers Cobra's generated "help" and
// "completion" commands and the hidden completion commands a shell invokes on
// every TAB press — none of those talk to the API.
var commandsWithoutAuth = map[string]bool{
	"login":                         true,
	"signup":                        true,
	"validate":                      true,
	"init":                          true,
	"version":                       true,
	"help":                          true,
	"completion":                    true,
	"workspace":                     true,
	cobra.ShellCompRequestCmd:       true,
	cobra.ShellCompNoDescRequestCmd: true,
}

// needsAuth reports whether cmd requires an authenticated session.
//
// It walks the parent chain rather than testing cmd.Name() alone: Name()
// returns only the leaf, so "heroctl completion bash" reports "bash" and would
// otherwise be treated as an authenticated command.
func needsAuth(cmd *cobra.Command) bool {
	// Bare "heroctl" only prints the help when nobody sits at a terminal.
	if !cmd.HasParent() && !interactive() {
		return false
	}
	for c := cmd; c != nil; c = c.Parent() {
		if commandsWithoutAuth[c.Name()] {
			return false
		}
	}
	return true
}

// activateWorkspace picks the workspace for this command, points the token
// store at its login and fills --project from it when the command has that flag
// and it was not given (except for commands marked with initNoWorkspaceProject).
func activateWorkspace(cmd *cobra.Command, flag string) (workspace.Workspace, error) {
	// The workspace commands manage the choice themselves; a stale one must not
	// stop somebody from fixing it.
	for c := cmd; c != nil; c = c.Parent() {
		if c.Name() == "workspace" {
			return workspace.Workspace{}, nil
		}
	}
	explicit := flag
	if explicit == "" {
		explicit = os.Getenv("HERO_WORKSPACE")
	}
	f, err := workspace.Load()
	if err != nil {
		return workspace.Workspace{}, err
	}
	name, ws, err := f.Active(explicit)
	if err != nil {
		return workspace.Workspace{}, err
	}
	auth.UseWorkspace(name)
	// init writes the project into files, so it takes only an explicit --project.
	if ws.Project != "" && cmd.Annotations[initNoWorkspaceProject] == "" {
		if pf := cmd.Flags().Lookup("project"); pf != nil && !pf.Changed {
			if err := pf.Value.Set(ws.Project); err != nil {
				return workspace.Workspace{}, err
			}
		}
	}
	return ws, nil
}
