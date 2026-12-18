package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// ── Go ──────────────────────────────────────────────────────────────────────

var (
	goVersionRe = regexp.MustCompile(`(?m)^go (\d+\.\d+)`)
	goMainRe    = regexp.MustCompile(`(?m)^package main\b`)
)

func detectGo(a *appFiles) (*detected, error) {
	dirs := map[string]bool{}
	for _, f := range a.source {
		if strings.HasSuffix(f.rel, ".go") && goMainRe.MatchString(f.text) {
			dirs[path.Dir(f.rel)] = true
		}
	}
	main := "."
	if !dirs["."] {
		list := make([]string, 0, len(dirs))
		for d := range dirs {
			list = append(list, d)
		}
		sort.Strings(list)
		switch len(list) {
		case 0:
			return nil, errors.New("go.mod is here, but no package main: there is no program to run")
		case 1:
			main = "./" + list[0]
		default:
			return nil, fmt.Errorf("there are several programs (%s): write a Dockerfile that builds the one to deploy, then run this again", strings.Join(list, ", "))
		}
	}
	if !dockerWordRe.MatchString(main) {
		return nil, fmt.Errorf("the directory %q has characters a Dockerfile would have to escape: write the Dockerfile yourself, then run this again", main)
	}
	version := "1.26"
	if m := goVersionRe.FindStringSubmatch(a.read("go.mod")); m != nil {
		version = m[1]
	}
	d := &detected{Lang: "go", Why: "go.mod", MemoryMB: 256}
	d.Port, d.PortFrom = a.findPort(8080, "a guess: none found in the source")
	d.Health, d.HealthFrom = a.findHealth()
	d.Dockerfile = fmt.Sprintf(goDockerfile, version, main, d.Port, d.Port)
	return d, nil
}

// ── Node ────────────────────────────────────────────────────────────────────

type packageJSON struct {
	Main            string            `json:"main"`
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

func (p packageJSON) uses(dep string) bool {
	_, a := p.Dependencies[dep]
	_, b := p.DevDependencies[dep]
	return a || b
}

// siteBuilders are the tools that build plain files, with the directory they write to.
var siteBuilders = []struct{ dep, dir, dev string }{
	{"react-scripts", "build", "react-scripts start"}, {"vite", "dist", "vite"}, {"astro", "dist", "astro dev"}, {"@vue/cli-service", "dist", "vue-cli-service serve"},
}

// dockerWordRe is what may stand in a Dockerfile command without quoting.
var dockerWordRe = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

func detectNode(a *appFiles) (*detected, error) {
	var p packageJSON
	if err := json.Unmarshal([]byte(a.read("package.json")), &p); err != nil {
		return nil, fmt.Errorf("package.json: %w", err)
	}
	install, prune := "npm install", "npm prune --omit=dev"
	switch a.firstOf("pnpm-lock.yaml", "yarn.lock", "package-lock.json") {
	case "pnpm-lock.yaml":
		install, prune = "corepack enable && pnpm install --frozen-lockfile", "pnpm prune --prod"
	case "yarn.lock":
		install, prune = "corepack enable && yarn install --frozen-lockfile", ""
	case "package-lock.json":
		install = "npm ci"
	}
	build := ""
	if p.Scripts["build"] != "" {
		build = "RUN npm run build\n"
	}

	// A start script that runs the development server, or none, means a built site.
	start := strings.TrimSpace(p.Scripts["start"])
	for _, b := range siteBuilders {
		if build != "" && p.uses(b.dep) && (start == "" || start == b.dev || strings.HasPrefix(start, b.dev+" ")) && !p.uses("@astrojs/node") {
			return &detected{Lang: "node", Why: "package.json, a site built with " + b.dep, Port: 80, PortFrom: "the web server of the image",
				Health: "/", HealthFrom: "the start page", MemoryMB: 256, Dockerfile: fmt.Sprintf(siteDockerfile, install, build, b.dir)}, nil
		}
	}

	command := `["npm", "start"]`
	if start == "" {
		entry := strings.TrimPrefix(p.Main, "./")
		if entry == "" || !a.has(entry) {
			entry = a.firstOf("server.js", "index.js", "app.js", "main.js", "server.mjs", "index.mjs", "server.ts", "index.ts")
		}
		if entry == "" || strings.HasSuffix(entry, ".ts") || !dockerWordRe.MatchString(entry) {
			return nil, errors.New(`package.json has no "start" script and there is no server.js or index.js: add the script that starts the app, then run this again`)
		}
		command = fmt.Sprintf(`["node", "%s"]`, entry)
	}
	d := &detected{Lang: "node", Why: "package.json", MemoryMB: 512}
	def, from := 3000, "a guess: none found in the source"
	if p.uses("next") {
		d.Why, def, from = "package.json with Next.js", 3000, "the default of Next.js"
	}
	d.Port, d.PortFrom = a.findPort(def, from)
	d.Health, d.HealthFrom = a.findHealth()
	if prune != "" {
		prune = "RUN " + prune + "\n"
	}
	d.Dockerfile = fmt.Sprintf(nodeDockerfile, install, build, prune, d.Port, d.Port, command)
	return d, nil
}

// ── Python ──────────────────────────────────────────────────────────────────

var (
	asgiAppRe = regexp.MustCompile(`(?m)^(\w+)(?:\s*:\s*\w+)?\s*=\s*(?:fastapi\.)?(?:FastAPI|Starlette)\(`)
	wsgiAppRe = regexp.MustCompile(`(?m)^(\w+)(?:\s*:\s*\w+)?\s*=\s*(?:flask\.)?Flask\(`)
	factoryRe = regexp.MustCompile(`(?m)^def create_app\(\s*\)`)
	moduleRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)
)

func detectPython(a *appFiles) (*detected, error) {
	install := "pip install --no-cache-dir -r requirements.txt"
	extra := "pip install --no-cache-dir "
	manifest := a.firstOf("requirements.txt", "pyproject.toml")
	switch {
	case manifest == "requirements.txt":
	case manifest == "":
		install, manifest = "pip install --no-cache-dir django", "manage.py"
	case a.has("uv.lock"):
		install, extra = "pip install --no-cache-dir uv && uv sync --frozen --no-dev", "uv pip install --no-cache "
	case a.has("poetry.lock"):
		install = "pip install --no-cache-dir poetry && poetry config virtualenvs.create false && poetry install --only main --no-root"
	default:
		install = "pip install --no-cache-dir ."
	}

	d := &detected{Lang: "python", Why: manifest, MemoryMB: 512}
	server, command := a.pythonServer(d)
	if command == "" {
		return nil, errors.New("no program found to start: init --existing knows FastAPI, Starlette, Flask and Django apps and a main.py, app.py or server.py. " +
			"Write a Dockerfile that starts yours, then run this again")
	}
	if server != "" && !strings.Contains(strings.ToLower(a.read(manifest)), server) {
		install += " && " + extra + server
	}
	d.Health, d.HealthFrom = a.findHealth()
	d.Dockerfile = fmt.Sprintf(pythonDockerfile, d.Port, install, d.Port, strings.ReplaceAll(command, "@PORT@", fmt.Sprint(d.Port)))
	return d, nil
}

// pythonServer finds what starts the app: the server package it needs, if any, and the
// command. A framework's app is started by a real server on a port of our choice; any
// other program opens its own.
func (a *appFiles) pythonServer(d *detected) (server, command string) {
	const chosen = "the start command in the new Dockerfile"
	if a.has("manage.py") {
		for _, f := range a.source {
			if path.Base(f.rel) == "wsgi.py" {
				if m := pythonModule(f.rel); m != "" {
					d.Why, d.Port, d.PortFrom = d.Why+" with Django", 8000, chosen
					return "gunicorn", `["gunicorn", "--bind", "0.0.0.0:@PORT@", "` + m + `"]`
				}
			}
		}
	}
	for _, k := range []struct {
		re              *regexp.Regexp
		name, server    string
		before, factory string
	}{
		{asgiAppRe, "FastAPI or Starlette", "uvicorn", `["uvicorn", "--host", "0.0.0.0", "--port", "@PORT@", "`, ""},
		{wsgiAppRe, "Flask", "gunicorn", `["gunicorn", "--bind", "0.0.0.0:@PORT@", "`, ""},
		{factoryRe, "Flask", "gunicorn", `["gunicorn", "--bind", "0.0.0.0:@PORT@", "`, "create_app()"},
	} {
		for _, f := range a.source {
			m, module := k.re.FindStringSubmatch(f.text), pythonModule(f.rel)
			if m == nil || module == "" {
				continue
			}
			object := k.factory
			if object == "" {
				object = m[1]
			}
			d.Why, d.Port, d.PortFrom = d.Why+" with "+k.name, 8000, chosen
			return k.server, k.before + module + ":" + object + `"]`
		}
	}
	if f := a.firstOf("main.py", "app.py", "server.py"); f != "" {
		d.Port, d.PortFrom = a.findPort(8080, "a guess: none found in the source")
		return "", `["python", "` + f + `"]`
	}
	return "", ""
}

// pythonModule is the import path of a file, "" when its name cannot be imported.
func pythonModule(rel string) string {
	m := strings.TrimSuffix(strings.ReplaceAll(strings.TrimSuffix(rel, ".py"), "/", "."), ".__init__")
	if !strings.HasSuffix(rel, ".py") || !moduleRe.MatchString(m) {
		return ""
	}
	return m
}
