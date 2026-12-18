package cmd

// initTemplate is one language's source file, Dockerfile and ignore rules.
type initTemplate struct {
	port int
	// fixedServer: the server listens on port and serves /healthz whatever the
	// environment says (nginx in the static starter). The others read PORT, fall
	// back to port, and answer the health check on the path in their source.
	fixedServer bool
	source      map[string]string // extra files, name -> content
	dockerfile  string
	ignore      string
	// heroToml and readme replace the generic ones when set (the agent starters).
	heroToml string
	readme   string
}

// The hello-world servers use only the language's standard library: nothing to install,
// nothing to pin, and a /healthz the platform's health check can use.
var initTemplates = map[string]initTemplate{
	"static": {
		port:        80,
		fixedServer: true,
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

FROM alpine:3.22
RUN adduser -D -u 10001 app
COPY --from=build /app /app
USER app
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
