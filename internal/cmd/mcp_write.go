package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/mcp"
)

// Schema helpers of the tools. "required" must be an array or absent: null
// breaks strict clients.
func mcpSchema(props map[string]any, required ...string) map[string]any {
	sc := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		sc["required"] = required
	}
	return sc
}

func mcpProjSchema(extra map[string]any, required ...string) map[string]any {
	props := map[string]any{"project": mcpStr("Project name as listed by list_projects")}
	for k, v := range extra {
		props[k] = v
	}
	return mcpSchema(props, append([]string{"project"}, required...)...)
}

func mcpAppSchema(extra map[string]any, required ...string) map[string]any {
	props := map[string]any{"app": mcpStr("App name of the deployment as listed by list_deployments")}
	for k, v := range extra {
		props[k] = v
	}
	return mcpProjSchema(props, append([]string{"app"}, required...)...)
}

func mcpStr(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func mcpInt(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
func mcpBool(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

// createTools are the write tools that create, configure and remove
// deployments. Each one is one API call (set_env reads first).
func (t *mcpTools) createTools() []mcp.Tool {
	envArg := map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"},
		"description": `Environment variables as NAME: value. Use "secret:NAME" as the value to refer to a secret stored with set_secret instead of putting it in plain text.`}
	sizes := func(extra map[string]any) map[string]any {
		out := map[string]any{
			"cpu":       mcpInt("Number of vCPUs, 1 to the organisation's limit (default 1)"),
			"memory_mb": mcpInt("Memory in MB, for example 512, 1024 or 2048 (default 512)"),
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	return []mcp.Tool{
		{Name: "create_project", Description: "Create a project: a named group of deployments with its own private network and secrets. " +
			"Needed once before the first deploy_app or create_sandbox. Returns the project. Fails if the name is taken.",
			InputSchema: mcpSchema(map[string]any{"name": mcpStr("Project name: lowercase letters, digits and hyphens, for example shop")}, "name"),
			Handler:     t.createProject},
		{Name: "deploy_app", Description: "Deploy a container image as a new app in its own MicroVM, billed per hour while it runs. " +
			"The image must listen on port (HTTP). Returns the app with its public url; it takes a minute to become healthy, " +
			"follow with get_deployment and get_logs. To ship a new version of an existing app use deploy_image instead. " +
			"May need a person's approval (see approval_id).",
			InputSchema: mcpProjSchema(sizes(map[string]any{
				"app":           mcpStr("App name, unique in the project: lowercase letters, digits and hyphens. Part of the address"),
				"image":         mcpStr("Container image reference with a version tag, for example ghcr.io/acme/web:1.4.2"),
				"port":          mcpInt("Port the app listens on inside the container (default 8080)"),
				"env":           envArg,
				"public":        mcpBool("true (default): reachable over HTTPS from the internet. false: only from other apps in the project"),
				"scale_to_zero": mcpBool("Stop after a while without requests and start again on the next one. Saves money for apps idle most of the day"),
				"health_path":   mcpStr("HTTP path that answers 200 when the app is ready (default /)"),
				"command":       mcpStr("Start command replacing the image's entrypoint, for example \"npm run start\""),
				"min_replicas":  mcpInt("Fewest instances to run (default 1)"),
				"max_replicas":  mcpInt("Most instances the autoscaler may start (default 1)"),
				"approval_id":   approvalArg,
			}), "app", "image"),
			Handler: t.deployApp},
		{Name: "create_sandbox", Description: "Create a sandbox: an isolated Linux MicroVM with its own persistent disk, for experiments, " +
			"builds and AI agents. Billed per hour while it runs. reset_sandbox returns it to a clean disk, delete_deployment removes it. May need a person's approval.",
			InputSchema: mcpProjSchema(sizes(map[string]any{
				"name":        mcpStr("Sandbox name, unique in the project: lowercase letters, digits and hyphens"),
				"disk_gb":     mcpInt("Size of the root disk in GB (default 20)"),
				"env":         envArg,
				"approval_id": approvalArg,
			}), "name"),
			Handler: t.createSandbox},
		{Name: "reset_sandbox", Destructive: true, Idempotent: true,
			Description: "Return a stopped sandbox to a fresh disk: call stop_deployment first, then start_deployment afterwards. A person can put the old disk back for 3 days; its name, size and env stay. May need a person's approval.",
			InputSchema: mcpAppSchema(map[string]any{"approval_id": approvalArg}), Handler: t.send(http.MethodPost, "/reset", nil)},
		{Name: "delete_deployment", Destructive: true, Idempotent: true,
			Description: "Delete an app or sandbox. A person can restore it for 7 days (a sandbox 3 days) with heroctl trash or on the platform; attached volumes stay. May need a person's approval.",
			InputSchema: mcpAppSchema(map[string]any{"approval_id": approvalArg}), Handler: t.send(http.MethodDelete, "", nil)},
		{Name: "set_env", Idempotent: true,
			Description: "Change environment variables of a deployment and redeploy it with them. By default the given variables " +
				"are added or overwritten and all others are kept; unset removes some; replace sends exactly the given set. May need a person's approval.",
			InputSchema: mcpAppSchema(map[string]any{
				"env":         envArg,
				"unset":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Names of variables to remove"},
				"replace":     mcpBool("true: the deployment gets exactly env, every other variable is removed (default false)"),
				"approval_id": approvalArg,
			}),
			Handler: t.setEnv},
		{Name: "set_secret", Idempotent: true,
			Description: "Store a secret (password, API key) in the project, encrypted. It can only be written, never read back. " +
				"Use it in set_env or deploy_app as \"secret:NAME\"; deployments that use it pick up a new value on their next deploy.",
			InputSchema: mcpProjSchema(map[string]any{
				"name":  mcpStr("Secret name, for example DATABASE_PASSWORD"),
				"value": mcpStr("The secret value"),
			}, "name", "value"),
			Handler: t.setSecret},
		{Name: "scale_deployment", Idempotent: true,
			Description: "Change the size or instance count of a deployment; it is redeployed with the new values. " +
				"Only what is given changes. Sandboxes can change only cpu and memory_mb. May need a person's approval.",
			InputSchema: mcpAppSchema(sizes(map[string]any{
				"min_replicas":  mcpInt("Fewest instances to run"),
				"max_replicas":  mcpInt("Most instances the autoscaler may start"),
				"scale_to_zero": mcpBool("Stop when idle and start on the next request"),
				"approval_id":   approvalArg,
			})),
			Handler: t.scale},
		{Name: "set_domains", Idempotent: true,
			Description: "Set the custom domains of a public app. Replaces the list; an empty list removes all. " +
				"Each domain needs a DNS CNAME to the app's hostname first; certificates are issued automatically. May need a person's approval.",
			InputSchema: mcpAppSchema(map[string]any{"domains": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
				"description": "Domains such as www.example.com"}, "approval_id": approvalArg}, "domains"),
			Handler: t.setDomains},
	}
}

// pick copies the given arguments that are present into body.
func pick(args, body map[string]any, keys ...string) map[string]any {
	for _, k := range keys {
		if v, ok := args[k]; ok {
			body[k] = v
		}
	}
	return body
}

func (t *mcpTools) createProject(ctx context.Context, args map[string]any) (any, error) {
	if t.onlyProject != "" {
		return nil, fmt.Errorf("this server is limited to project %q", t.onlyProject)
	}
	name, err := mcp.String(args, "name")
	if err != nil {
		return nil, err
	}
	p, err := t.deps.Client.CreateProject(ctx, name)
	if err != nil {
		return nil, err
	}
	return map[string]any{"project": p.Name, "id": p.ID}, nil
}

// create posts a new deployment and answers with its view.
func (t *mcpTools) create(ctx context.Context, args, body map[string]any) (any, error) {
	p, err := t.project(ctx, args)
	if err != nil {
		return nil, err
	}
	var d client.Deployment
	if err := t.deps.Client.Send(withApproval(ctx, args), http.MethodPost, "/api/v1/projects/"+p.ID+"/deployments", body, &d); err != nil {
		return nil, err
	}
	if d.ServiceScope == "" {
		// The answer leaves it out; a private app has no public url.
		d.ServiceScope, _ = body["service_scope"].(string)
	}
	return deploymentView(d), nil
}

func (t *mcpTools) deployApp(ctx context.Context, args map[string]any) (any, error) {
	app, err := mcp.String(args, "app")
	if err != nil {
		return nil, err
	}
	image, err := mcp.String(args, "image")
	if err != nil {
		return nil, err
	}
	body := pick(args, map[string]any{"app_name": app, "image": image},
		"port", "cpu", "memory_mb", "env", "scale_to_zero", "health_path", "command", "min_replicas", "max_replicas")
	// The tool documents "/" as the default, the API requires a value.
	if hp, _ := body["health_path"].(string); hp == "" {
		body["health_path"] = "/"
	}
	if public, ok := args["public"].(bool); ok && !public {
		body["service_scope"] = "internal"
	}
	return t.create(ctx, args, body)
}

func (t *mcpTools) createSandbox(ctx context.Context, args map[string]any) (any, error) {
	name, err := mcp.String(args, "name")
	if err != nil {
		return nil, err
	}
	return t.create(ctx, args, pick(args, map[string]any{"app_name": name, "kind": "sandbox"}, "cpu", "memory_mb", "disk_gb", "env"))
}

// send is a tool that sends method and body (built from the arguments) to
// the deployment path plus sub.
func (t *mcpTools) send(method, sub string, body func(map[string]any) (any, error)) func(context.Context, map[string]any) (any, error) {
	return func(ctx context.Context, args map[string]any) (any, error) {
		p, app, err := t.target(ctx, args)
		if err != nil {
			return nil, err
		}
		var b any
		if body != nil {
			if b, err = body(args); err != nil {
				return nil, err
			}
		}
		path := "/api/v1/projects/" + p.ID + "/deployments/" + url.PathEscape(app) + sub
		if err := t.deps.Client.Send(withApproval(ctx, args), method, path, b, nil); err != nil {
			return nil, err
		}
		return map[string]any{"app": app, "ok": true}, nil
	}
}

func (t *mcpTools) scale(ctx context.Context, args map[string]any) (any, error) {
	return t.send(http.MethodPost, "/resources", func(args map[string]any) (any, error) {
		body := pick(args, map[string]any{}, "cpu", "memory_mb", "min_replicas", "max_replicas", "scale_to_zero")
		if len(body) == 0 {
			return nil, errors.New("give at least one of cpu, memory_mb, min_replicas, max_replicas, scale_to_zero")
		}
		return body, nil
	})(ctx, args)
}

func (t *mcpTools) setDomains(ctx context.Context, args map[string]any) (any, error) {
	return t.send(http.MethodPut, "/domains", func(args map[string]any) (any, error) {
		domains, ok := args["domains"].([]any)
		if !ok {
			return nil, errors.New(`argument "domains" is required (an empty list removes all)`)
		}
		return map[string]any{"domains": domains}, nil
	})(ctx, args)
}

func (t *mcpTools) setSecret(ctx context.Context, args map[string]any) (any, error) {
	p, err := t.project(ctx, args)
	if err != nil {
		return nil, err
	}
	name, err := mcp.String(args, "name")
	if err != nil {
		return nil, err
	}
	value, err := mcp.String(args, "value")
	if err != nil {
		return nil, err
	}
	if err := t.deps.Client.SetSecret(ctx, p.ID, name, value); err != nil {
		return nil, err
	}
	return map[string]any{"secret": name, "stored": true, "use_as": "secret:" + name}, nil
}

func (t *mcpTools) setEnv(ctx context.Context, args map[string]any) (any, error) {
	p, app, err := t.target(ctx, args)
	if err != nil {
		return nil, err
	}
	given, _ := args["env"].(map[string]any)
	unset, _ := args["unset"].([]any)
	if len(given) == 0 && len(unset) == 0 && args["replace"] != true {
		return nil, errors.New("give env, unset or replace")
	}
	env := map[string]string{}
	if args["replace"] != true {
		d, err := t.deps.Client.GetDeployment(ctx, p.ID, app)
		if err != nil {
			return nil, err
		}
		for k, v := range d.Env {
			if v == "***" {
				return nil, errors.New("the current values of this deployment cannot be read back; send the complete set with replace true")
			}
			env[k] = v
		}
	}
	for k, v := range given {
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("env value of " + k + " must be a string")
		}
		env[k] = s
	}
	for _, k := range unset {
		if s, ok := k.(string); ok {
			delete(env, s)
		}
	}
	if err := t.deps.Client.SetDeploymentEnv(withApproval(ctx, args), p.ID, app, env); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(env))
	for k := range env {
		names = append(names, k)
	}
	sort.Strings(names)
	return map[string]any{"app": app, "ok": true, "variables": names}, nil
}
