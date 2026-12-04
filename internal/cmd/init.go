package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// heroctl init writes a starter app for an existing Infra-Heroes project: everything a
// deployable app needs next to its code. The project is chosen with --project; it only
// shapes the printed instructions, the README and the GitHub workflows, and is never
// stored (hero.toml has no project key). Without it the starter has no workflows and
// the instructions use a <project> placeholder.
// It never talks to the API and never overwrites a file that is already there.

// initNoWorkspaceProject marks a command whose --project must not be filled from the
// active workspace: the project of a starter is written into files, so only an explicit
// choice may end up there.
const initNoWorkspaceProject = "heroctl/no-workspace-project"

var initNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,38}[a-z0-9]$|^[a-z0-9]$`)

// initTemplate is one language's source file, Dockerfile and ignore rules.
type initTemplate struct {
	port       int
	source     map[string]string // extra files, name -> content
	dockerfile string
	ignore     string
	// heroToml and readme replace the generic ones when set (the agent starters).
	heroToml string
	readme   string
}

// The hello-world servers use only the language's standard library: nothing to install,
// nothing to pin, and a /healthz the platform's health check can use.
var initTemplates = map[string]initTemplate{
	"static": {
		port: 80,
		source: map[string]string{"index.html": `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>@NAME@</title></head>
<body><h1>@NAME@</h1><p>Deployed with heroctl.</p></body>
</html>
`,
			"healthz": "ok\n"},
		dockerfile: `FROM nginx:1.27-alpine
COPY index.html healthz /usr/share/nginx/html/
EXPOSE 80
`,
		ignore: ".git\nREADME.md\n",
	},
	"go": {
		port: 8080,
		source: map[string]string{
			"main.go": `package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"time"
)

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "ok") })
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "Hello from @NAME@") })

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	srv := &http.Server{Addr: ":" + port, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
`,
			"go.mod": "module @NAME@\n\ngo 1.26\n",
		},
		dockerfile: `FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 go build -o /app .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /app /app
EXPOSE 8080
ENTRYPOINT ["/app"]
`,
		ignore: ".git\nREADME.md\n",
	},
	"python": {
		port: 8080,
		source: map[string]string{"app.py": `import os
from http.server import BaseHTTPRequestHandler, HTTPServer


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        body = b"ok\n" if self.path == "/healthz" else b"Hello from @NAME@\n"
        self.send_response(200)
        self.send_header("Content-Type", "text/plain; charset=utf-8")
        self.end_headers()
        self.wfile.write(body)


if __name__ == "__main__":
    HTTPServer(("", int(os.getenv("PORT", "8080"))), Handler).serve_forever()
`},
		dockerfile: `FROM python:3.13-slim
ENV PYTHONUNBUFFERED=1
WORKDIR /app
COPY app.py .
RUN useradd --system --uid 10001 app
USER app
EXPOSE 8080
CMD ["python", "app.py"]
`,
		ignore: ".git\n.venv\n__pycache__\nREADME.md\n",
	},
	"node": {
		port: 8080,
		source: map[string]string{"server.js": `const http = require("node:http");

http
  .createServer((req, res) => {
    res.setHeader("Content-Type", "text/plain; charset=utf-8");
    res.end(req.url === "/healthz" ? "ok\n" : "Hello from @NAME@\n");
  })
  .listen(Number(process.env.PORT || 8080));
`,
			"package.json": `{
  "name": "@NAME@",
  "version": "0.1.0",
  "private": true,
  "scripts": { "start": "node server.js" }
}
`},
		dockerfile: `FROM node:22-alpine
WORKDIR /app
COPY package.json server.js ./
USER node
EXPOSE 8080
CMD ["node", "server.js"]
`,
		ignore: ".git\nnode_modules\nREADME.md\n",
	},
}

const initHeroToml = `[app]
name = "@NAME@"

[deploy]
cpu = 1
memory_mb = 256
port = @PORT@
health_path = "/healthz"

[env]
LOG_LEVEL = "info"
`

const initReadmeRun = `# @NAME@

A starter app for Infra-Heroes.

## Run it

` + "```" + `bash
heroctl login
heroctl deploy --project @PROJECT@
` + "```" + `

@PROJECTNOTE@` + "`hero.toml`" + ` describes the deployment: size, port, health check, environment and secrets.
Check it with ` + "`heroctl validate`" + `.

## Deploy from CI

`

// With a project the workflows are already in .github/workflows, so only the deploy
// token and the repository secret are missing; `heroctl ci github` would refuse to
// overwrite them.
const initReadmeCIWorkflows = `The workflows in ` + "`.github/workflows`" + ` deploy to the project ` + "`@PROJECT@`" + ` on every push to
` + "`main`" + ` and give pull requests a preview. They need a deploy token as the repository secret
` + "`HERO_TOKEN`" + `:

` + "```" + `bash
heroctl tokens create --name github --scope deploy --project @PROJECT@
gh secret set HERO_TOKEN
` + "```" + `
`

const initReadmeCINoWorkflows = `This starter has no workflows yet. Write them for your project, then follow the two steps
it prints to create the deploy token and the repository secret ` + "`HERO_TOKEN`" + `:

` + "```" + `bash
heroctl ci github --project <project> --preview
` + "```" + `

(Add ` + "`--set-secret`" + ` to create the token and set the secret in one step; it needs ` + "`gh`" + `.)
`

const initReadmeDevelop = `
## Develop

` + "```" + `bash
pre-commit install
` + "```" + `
`

// initProjectNote explains the <project> placeholder of a starter without a project.
const initProjectNote = "`<project>` is the name of an existing Infra-Heroes project (list yours with\n`heroctl projects list`).\n\n"

const initPreCommit = `repos:
  - repo: https://github.com/pre-commit/pre-commit-hooks
    rev: v5.0.0
    hooks:
      - id: trailing-whitespace
      - id: end-of-file-fixer
      - id: check-yaml
      - id: check-toml
      - id: check-merge-conflict
      - id: detect-private-key
  - repo: https://github.com/hadolint/hadolint
    rev: v2.12.0
    hooks:
      - id: hadolint-docker
`

const initGitignore = `.env
.env.*
*.log
.DS_Store
.idea/
.vscode/
`

func initCmd() *cobra.Command {
	var name, lang, project string
	var force, noGit bool

	cmd := &cobra.Command{
		Use:         "init [directory]",
		Short:       "Create a starter app: hero.toml, Dockerfile and a hello-world server",
		Annotations: map[string]string{initNoWorkspaceProject: "true"},
		Long: `Creates a starter app in a directory (default: the current one), ready for its first deploy
to an existing Infra-Heroes project:

  hero.toml                      the deployment: size, port, health check, environment
  Dockerfile, .dockerignore      a small image for the chosen language
  a hello-world server           with /healthz, standard library only
  README.md                      how to deploy and develop
  .pre-commit-config.yaml        whitespace, YAML/TOML, private-key and Dockerfile checks
  .gitignore
  .github/workflows/             with --project: deploy.yml (deploy on push) and preview.yml
                                 (pull requests), both targeting that project

and runs git init unless it is already a repository. Existing files are never overwritten
unless you pass --force. Nothing is sent anywhere; the project is not stored, it only
appears in the printed instructions, the README and the workflows. Without --project the
instructions say <project>, and "heroctl ci github --project <project> --preview" writes
the workflows later. Languages: static, go, node, python.

Already have an app? You need a Dockerfile and a hero.toml (see heroctl validate), not init.

  heroctl init my-app --lang go --project my-project
  heroctl init --lang python          in the current directory`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			abs, err := filepath.Abs(dir)
			if err != nil {
				return err
			}
			if name == "" {
				name = initSafeName(filepath.Base(abs))
			}
			if !initNameRe.MatchString(name) {
				return fmt.Errorf("--name %q must be lower case letters, digits and hyphens (1 to 40 characters)", name)
			}
			tmpl, ok := initTemplates[lang]
			if !ok {
				return fmt.Errorf("--lang %q is not one of: %s", lang, strings.Join(initLanguages(), ", "))
			}

			if project != "" && !ciProjectRe.MatchString(project) {
				return fmt.Errorf("--project %q is not a project name (letters, digits, '.', '_' and '-')", project)
			}

			files := initFiles(name, project, tmpl)
			// The generated hero.toml has to be one the CLI itself accepts.
			if _, err := toml.Parse(strings.NewReader(files["hero.toml"])); err != nil {
				return fmt.Errorf("internal error: the generated hero.toml is invalid: %w", err)
			}

			if !force {
				var clashes []string
				for rel := range files {
					if _, err := os.Stat(filepath.Join(abs, rel)); err == nil {
						clashes = append(clashes, rel)
					}
				}
				if len(clashes) > 0 {
					sort.Strings(clashes)
					return fmt.Errorf("these files exist already: %s (use --force to overwrite them)", strings.Join(clashes, ", "))
				}
			}

			names := make([]string, 0, len(files))
			for rel := range files {
				names = append(names, rel)
			}
			sort.Strings(names)
			for _, rel := range names {
				path := filepath.Join(abs, rel)
				// The files are copied into the app's image and read there by a non-root
				// user (nginx, USER node, USER app), so they must be world-readable.
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { // #nosec G301 -- starter directories must be traversable by the image's non-root user
					return err
				}
				if err := os.WriteFile(path, []byte(files[rel]), 0o644); err != nil { // #nosec G306 -- starter source files must be readable by the image's non-root user
					return err
				}
				// WriteFile keeps the mode of a file that exists (--force) and applies the
				// umask to a new one; set the mode itself so both end up 0644.
				if err := os.Chmod(path, 0o644); err != nil { // #nosec G302 -- starter source files must be readable by the image's non-root user
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Wrote %s\n", rel)
			}

			if !noGit {
				if _, err := os.Stat(filepath.Join(abs, ".git")); err != nil {
					if git, lookErr := exec.LookPath("git"); lookErr == nil {
						c := exec.CommandContext(cmd.Context(), git, "init", "-q") // #nosec G204 -- fixed program and arguments
						c.Dir = abs
						if out, runErr := c.CombinedOutput(); runErr != nil {
							_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "git init failed: %v: %s\n", runErr, strings.TrimSpace(string(out)))
						} else {
							_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Ran git init")
						}
					}
				}
			}

			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintln(out, "\nNext:")
			if dir != "." {
				_, _ = fmt.Fprintf(out, "  cd %s\n", dir)
			}
			if project == "" {
				_, _ = fmt.Fprint(out, "  heroctl login\n  heroctl deploy --project <project>\n\n")
				_, _ = fmt.Fprint(out, "<project> is the name of an existing Infra-Heroes project (see: heroctl projects list).\n")
			} else {
				_, _ = fmt.Fprintf(out, "  heroctl login\n  heroctl deploy --project %s\n", project)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "App name (default: the directory name)")
	cmd.Flags().StringVar(&project, "project", "", "Existing Infra-Heroes project the app deploys to; used in the instructions, README and GitHub workflows only (default: none, no workflows)")
	cmd.Flags().StringVar(&lang, "lang", "static", "Language of the starter app: "+strings.Join(initLanguages(), ", "))
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite files that exist already")
	cmd.Flags().BoolVar(&noGit, "no-git", false, "Do not run git init")
	return cmd
}

func initLanguages() []string {
	langs := make([]string, 0, len(initTemplates))
	for l := range initTemplates {
		langs = append(langs, l)
	}
	sort.Strings(langs)
	return langs
}

// initSafeName turns a directory name into an app name: lower case, hyphens for anything else.
func initSafeName(base string) string {
	var b strings.Builder
	lastHyphen := true
	for _, r := range strings.ToLower(base) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastHyphen = false
		case !lastHyphen:
			b.WriteByte('-')
			lastHyphen = true
		}
	}
	name := strings.Trim(b.String(), "-")
	if len(name) > 40 {
		name = strings.Trim(name[:40], "-")
	}
	if name == "" {
		return "my-app"
	}
	return name
}

// initFiles is every file of a starter app, by relative path. The project, when given,
// must already be valid (ciProjectRe): it goes straight into the workflow YAML. Without
// one there are no workflow files.
func initFiles(name, project string, t initTemplate) map[string]string {
	fill := strings.NewReplacer("@NAME@", name, "@PORT@", fmt.Sprint(t.port))
	heroToml := initHeroToml
	if t.heroToml != "" {
		heroToml = t.heroToml
	}
	readme := initReadmeFor(project)
	if t.readme != "" {
		readme = agentReadmeFor(t.readme, project)
	}
	files := map[string]string{
		"hero.toml":               fill.Replace(heroToml),
		"Dockerfile":              t.dockerfile,
		".dockerignore":           t.ignore,
		".gitignore":              initGitignore,
		"README.md":               fill.Replace(readme),
		".pre-commit-config.yaml": initPreCommit,
	}
	if project != "" {
		files[filepath.Join(".github", "workflows", "deploy.yml")] = ciWorkflow(deployWorkflow, project, "main", "")
		files[filepath.Join(".github", "workflows", "preview.yml")] = ciWorkflow(previewWorkflow, project, "main", "")
	}
	for rel, content := range t.source {
		files[rel] = fill.Replace(content)
	}
	return files
}

// agentReadmeFor fills in the project of an agent starter's README.
func agentReadmeFor(readme, project string) string {
	if project == "" {
		return strings.NewReplacer("@PROJECT@", "<project>", "@PROJECTNOTE@", initProjectNote).
			Replace(readme + "\n## Deploy from CI\n\n" + initReadmeCINoWorkflows)
	}
	return strings.NewReplacer("@PROJECT@", project, "@PROJECTNOTE@", "").
		Replace(readme + "\n## Deploy from CI\n\n" + initReadmeCIWorkflows)
}

// initReadmeFor is the README with @NAME@ still to fill in.
func initReadmeFor(project string) string {
	if project == "" {
		return strings.NewReplacer("@PROJECT@", "<project>", "@PROJECTNOTE@", initProjectNote).
			Replace(initReadmeRun + initReadmeCINoWorkflows + initReadmeDevelop)
	}
	return strings.NewReplacer("@PROJECT@", project, "@PROJECTNOTE@", "").
		Replace(initReadmeRun + initReadmeCIWorkflows + initReadmeDevelop)
}
