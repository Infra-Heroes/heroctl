// Package cmd defines all heroctl Cobra commands.
package cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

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
	// login makes the client for a command that runs without one; see ensureClient.
	login func(*cobra.Command) error
}

// Execute is the entry point called from main.
func Execute() {
	root := newRootCmd()
	err := checkSubcommand(root, os.Args[1:])
	if err == nil {
		err = root.Execute()
	}
	if err != nil {
		var exit *ExitCodeError
		if errors.As(err, &exit) {
			os.Exit(exit.Code)
		}
		_, _ = fmt.Fprintln(os.Stderr, "Error:", withHint(root, err))
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	var deps Deps
	sess := &session{deps: &deps}
	deps.login = sess.login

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
			ws, err := sess.open(cmd)
			if err != nil || !needsAuth(cmd) || cmd.Annotations[loginAfterChecks] != "" {
				return err
			}
			// The MCP server speaks JSON-RPC on stdio; it has get_* tools for this.
			if cmd.Name() != "mcp" {
				warnMaintenance(cmd.Context(), cmd.ErrOrStderr(), deps.ServerURL)
			}
			return sess.connect(cmd, ws)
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
		statusCmd(&deps),
		topCmd(&deps),
		openCmd(&deps),
		appExecCmd(&deps),
		appConsoleCmd(&deps),
		sandboxCmd(&deps),
		membersCmd(&deps),
		auditCmd(&deps),
		notificationsCmd(&deps),
		acceptInviteCmd(&deps),

		deployCmd(&deps),
		jobsCmd(&deps),
		ciCmd(&deps),
		logsCmd(&deps),
		volumesCmd(&deps),
		imagesCmd(&deps),
		dbCmd(&deps),
		domainsCmd(&deps),
		networkCmd(&deps),
		secretsCmd(&deps),
		trashCmd(&deps),
		tokensCmd(&deps),
		agentsCmd(&deps),
		approvalsCmd(&deps),
		mcpCmd(&deps),
		teamsCmd(&deps),
		tuiCmd(&deps),
		versionCmd(),
		validateCmd(&deps),
		initCmd(&deps),
		workspaceCmd(),
	)

	root.PersistentFlags().StringVar(&sess.token, "token", "", "Authenticate using a personal access token (or set HERO_TOKEN)")
	root.PersistentFlags().StringVar(&sess.approval, "approval", "", "Send this approval id with the request, after a person approved it (or set HERO_APPROVAL)")
	root.PersistentFlags().StringVar(&sess.org, "org", "", "Organisation to act in, by name or id, when you belong to several (or set HERO_ORG)")
	root.PersistentFlags().StringVar(&sess.workspace, "workspace", "", "Workspace to use for this command (default: HERO_WORKSPACE, then the active one)")

	registerCompletions(root, &deps)
	showUsageOnWrongArgs(root)
	root.SetFlagErrorFunc(flagProblem)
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

// loginAfterChecks marks a command that needs a login, but first checks what needs none
// and then calls ensureClient itself.
const loginAfterChecks = "heroctl/login-after-checks"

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

// projectNameFlag is the --project flag of cmd if its value is the name of one project,
// else nil. The repeatable --project of "members invite" is a list of <project-id>:<role>.
func projectNameFlag(cmd *cobra.Command) *pflag.Flag {
	if f := cmd.Flags().Lookup("project"); f != nil && f.Value.Type() == "string" {
		return f
	}
	return nil
}

// activateWorkspace picks the workspace for this command, points the token
// store at its login and fills --project from it when the command takes a project's name
// there and it was not given (except for commands marked with initNoWorkspaceProject).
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
		if pf := projectNameFlag(cmd); pf != nil && !pf.Changed {
			// Through the flag set, which marks it as given: where --project is
			// required, cobra would otherwise still miss it.
			if err := cmd.Flags().Set(pf.Name, ws.Project); err != nil {
				return workspace.Workspace{}, err
			}
		}
	}
	return ws, nil
}
