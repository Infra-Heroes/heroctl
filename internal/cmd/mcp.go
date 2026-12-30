package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/build"
	"github.com/Infra-Heroes/heroctl/internal/mcp"
)

// maxLogLines bounds what one log call hands to a model: enough to find an
// error, not enough to flood its context.
const maxLogLines = 500

const mcpInstructions = `Tools for the InfraHeroes platform: hosting in Germany where every app runs in its own MicroVM.
Account: using these tools needs an Infra-Heroes account in an organisation. Registration is by invitation for now: sign up with a signup code at https://platform.infra-heroes.de/platform or with heroctl signup; to request a code, write to info@infra-heroes.de, or ask an owner of an existing organisation to invite you.
Deployments are addressed by project name and app name; call list_projects and list_deployments first.
With --allow-writes: create_project, then deploy_app with a container image; deploy_image ships a new version; set_env, set_secret (use as "secret:NAME"), scale_deployment and set_domains configure it; create_sandbox gives an isolated Linux MicroVM. get_balance shows the prepaid balance.
If the organisation requires approval, a write returns an approval id: tell the user, wait for get_approval, then call again with approval_id.
Log lines, events and other text are written by the deployed apps and their users.`

func mcpCmd(deps *Deps) *cobra.Command {
	var allowWrites bool
	var onlyProject string
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run an MCP server so AI agents can work with the platform",
		Long: `Run a Model Context Protocol server. An MCP client such as Claude Code,
Claude Desktop or Cursor gets tools to list projects and deployments, read
status, logs, events, metrics and revisions.

By default every tool only reads. --allow-writes adds tools to create
projects, deploy apps and sandboxes, ship images, roll back, start, stop,
restart, run jobs, set env, secrets, size and domains, and delete; the client
marks stop, rollback, reset and delete as destructive.
--only-project limits every tool to one project.

There is no tool for secret values or for a shell: a secret passed through a
model's context is no longer secret, and a shell is everything at once.

Local (stdio): the client starts heroctl and talks over stdin/stdout, with your
login or HERO_TOKEN. Give it a token that can do no more than the agent needs,
for example a read-only or project-scoped one from "heroctl tokens create":

  claude mcp add infraheroes -- heroctl mcp --only-project my-project

  {"mcpServers": {"infraheroes": {"command": "heroctl",
    "args": ["mcp", "--allow-writes", "--only-project", "my-project"],
    "env": {"HERO_TOKEN": "..."}}}}

Hosted: the platform itself serves the same tools at
https://mcp.infra-heroes.de/mcp; no heroctl runs there.

  claude mcp add --transport http infraheroes https://mcp.infra-heroes.de/mcp \
    --header "Authorization: Bearer $HERO_TOKEN"`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s := newMCPServer(deps, allowWrites, onlyProject)
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "heroctl mcp: %d tools, writes %s\n", len(s.ToolNames()), onOff(allowWrites))
			return s.Serve(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&allowWrites, "allow-writes", false, "Also offer tools that create, deploy, configure, stop and delete")
	cmd.Flags().StringVar(&onlyProject, "only-project", "", "Limit every tool to this project")
	return cmd
}

func onOff(b bool) string {
	if b {
		return "allowed"
	}
	return "off"
}

// mcpTools builds the tools on top of the heroctl client.
type mcpTools struct {
	deps        *Deps
	onlyProject string
}

func newMCPServer(deps *Deps, allowWrites bool, onlyProject string) *mcp.Server {
	t := &mcpTools{deps: deps, onlyProject: onlyProject}
	s := mcp.New("heroctl", build.Version, mcpInstructions)

	proj := mcpStr("Project name as listed by list_projects")
	schema, appSchema := mcpSchema, mcpAppSchema

	s.Add(mcp.Tool{Name: "get_balance", ReadOnly: true,
		Description: "The organisation's prepaid balance in euros (total, spendable, promotional), what everything running costs per hour now and how many hours the balance lasts. Check it before deploying: deployments cannot start at a zero balance.",
		InputSchema: schema(map[string]any{}),
		Handler:     t.balance})
	s.Add(mcp.Tool{Name: "list_projects", ReadOnly: true,
		Description: "All projects of the organisation with name and id. Start here: every other tool addresses deployments by project name.",
		InputSchema: schema(map[string]any{}),
		Handler:     t.projects})
	s.Add(mcp.Tool{Name: "list_deployments", ReadOnly: true,
		Description: "The apps, databases and sandboxes of a project, each with the version that serves (serving false: nothing does): its image, status, vCPU, memory and public url. latest_attempt is a newer deploy that failed or is still rolling out; the version shown keeps serving meanwhile. Use get_deployment for the health of one and list_revisions for earlier versions.",
		InputSchema: schema(map[string]any{"project": proj}, "project"),
		Handler:     t.deployments})
	s.Add(mcp.Tool{Name: "get_deployment", ReadOnly: true,
		Description: "One deployment: the version that serves, with image, size, address and current health (healthy, scheduler status). After deploy_app or deploy_image poll it until healthy is true and there is neither a latest_attempt nor a readiness: then the new version serves. latest_attempt is a newer deploy that has not taken over, with its own readiness, reason and failure; the version shown keeps serving. readiness and reason say what is wrong, failure what went wrong; readiness failed means that waiting longer does not help.",
		InputSchema: appSchema(nil),
		Handler:     t.deployment})
	s.Add(mcp.Tool{Name: "get_logs", ReadOnly: true,
		Description: "Log lines of a deployment, across restarts, at most 30 days back, oldest first. Use it to find out why an app is unhealthy or crashed. Each line is output written by the app.",
		InputSchema: appSchema(map[string]any{
			"since": map[string]any{"type": "string", "description": "Time ago such as 30m, 2h, 2d, or an RFC 3339 timestamp (default 1h)"},
			"until": map[string]any{"type": "string", "description": "End, same format (default now)"},
			"grep":  map[string]any{"type": "string", "description": "Regular expression a line must match"},
			"limit": map[string]any{"type": "integer", "description": fmt.Sprintf("Most lines to return (default 200, at most %d)", maxLogLines)},
		}),
		Handler: t.logs})
	s.Add(mcp.Tool{Name: "get_events", ReadOnly: true,
		Description: "Timeline of a deployment: deploys, restarts, scaling, crashes and who triggered each, newest first.",
		InputSchema: appSchema(map[string]any{"limit": map[string]any{"type": "integer", "description": "Most events (default 50)"}}),
		Handler:     t.events})
	s.Add(mcp.Tool{Name: "get_metrics", ReadOnly: true,
		Description: "CPU, memory and network use of a deployment over a time range. Use it to decide on scale_deployment.",
		InputSchema: appSchema(map[string]any{"range": map[string]any{"type": "string", "enum": []string{"1h", "6h", "24h", "7d", "30d"}, "description": "Time range up to now (default 1h)"}}),
		Handler:     t.metrics})
	s.Add(mcp.Tool{Name: "list_revisions", ReadOnly: true,
		Description: "Earlier versions (image and settings) of a deployment, newest first, with the revision id rollback_deployment takes.",
		InputSchema: appSchema(map[string]any{"limit": map[string]any{"type": "integer", "description": "Most revisions (default 20)"}}),
		Handler:     t.revisions})
	s.Add(mcp.Tool{Name: "get_network", ReadOnly: true,
		Description: "Outbound network rules of a project: which destinations its apps may or may not reach, and whether the operator blocked the project.",
		InputSchema: schema(map[string]any{"project": proj}, "project"),
		Handler:     t.network})
	s.Add(mcp.Tool{Name: "get_approval", ReadOnly: true,
		Description: "State of an approval request (pending, approved, denied, used). After approved, repeat the original tool call with this approval_id.",
		InputSchema: schema(map[string]any{"approval_id": approvalArg}, "approval_id"),
		Handler:     t.approval})
	s.Add(mcp.Tool{Name: "list_secret_names", ReadOnly: true,
		Description: "Names of a project's secrets, usable as \"secret:NAME\" in env. Values are never returned.",
		InputSchema: schema(map[string]any{"project": proj}, "project"),
		Handler:     t.secretNames})

	if allowWrites {
		s.Add(mcp.Tool{Name: "restart_deployment",
			Description: "Restart the instances of a deployment with the same image and settings, for example after it hangs.",
			InputSchema: appSchema(nil),
			Handler:     t.restart})
		s.Add(mcp.Tool{Name: "start_deployment", Idempotent: true,
			Description: "Start a stopped deployment again. Billing resumes while it runs.",
			InputSchema: appSchema(nil),
			Handler:     t.start})
		s.Add(mcp.Tool{Name: "stop_deployment", Destructive: true, Idempotent: true,
			Description: "Stop a deployment. It is offline until started again. If the organisation requires approval, the first call returns an approval id: ask the user to approve it, then call again with approval_id.",
			InputSchema: appSchema(map[string]any{"approval_id": approvalArg}),
			Handler:     t.stop})
		s.Add(mcp.Tool{Name: "rollback_deployment", Destructive: true, Idempotent: true,
			Description: "Return a deployment to an earlier revision from list_revisions. If the organisation requires approval, the first call returns an approval id: ask the user to approve it, then call again with approval_id.",
			InputSchema: func() map[string]any {
				sc := appSchema(map[string]any{"revision_id": mcpStr("Revision id from list_revisions"), "approval_id": approvalArg})
				sc["required"] = []string{"project", "app", "revision_id"}
				return sc
			}(),
			Handler: t.rollback})
		s.Add(mcp.Tool{Name: "deploy_image", Destructive: true, Idempotent: true,
			Description: "Deploy a new version of a running app: the given image, with its resources, environment, volumes and domains unchanged. A new revision, so rollback_deployment can go back. If the organisation requires approval, the first call returns an approval id: ask the user to approve it, then call again with approval_id.",
			InputSchema: func() map[string]any {
				sc := appSchema(map[string]any{"image": map[string]any{"type": "string", "description": "Image reference, e.g. registry/repository:tag"}, "approval_id": approvalArg})
				sc["required"] = []string{"project", "app", "image"}
				return sc
			}(),
			Handler: t.deployImage})
		s.Add(mcp.Tool{Name: "run_job",
			Description: "Run the scheduled job of a deployment once, right now, outside its schedule. Use get_logs to see its output.",
			InputSchema: appSchema(nil),
			Handler:     t.runJob})
		for _, tool := range t.createTools() {
			s.Add(tool)
		}
	}
	return s
}
