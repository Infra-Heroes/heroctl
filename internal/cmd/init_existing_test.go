package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// appDir writes the files of an app into a new directory named shop.
func appDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "shop")
	for rel, text := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func readIn(t *testing.T, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type files = map[string]string

func TestInitExistingDetects(t *testing.T) {
	const express = "const app = express();\napp.get('/health', (q, r) => r.send('ok'));\napp.listen(process.env.PORT || 4000);\n"
	for name, tc := range map[string]struct {
		files        files
		lang, health string
		port         int
		docker       []string // parts of the Dockerfile
	}{
		"go at the top": {files{"go.mod": "module shop\n\ngo 1.25.3\n", "main.go": "package main\nfunc main() {\n\tport := os.Getenv(\"PORT\")\n\tif port == \"\" {\n\t\tport = \"9090\"\n\t}\n\tmux.HandleFunc(\"GET /healthz\", h)\n}"},
			"go", "/healthz", 9090, []string{"golang:1.25-alpine", "/out/app .\n", "EXPOSE 9090"}},
		"go in cmd": {files{"go.mod": "module shop\n", "cmd/api/main.go": "package main\nvar addr = \":8085\"\n", "internal/x/x.go": "package x\n"},
			"go", "", 8085, []string{"golang:1.26-alpine", "./cmd/api", "EXPOSE 8085"}},
		"express with npm": {files{"package.json": `{"scripts":{"start":"node server.js"}}`, "package-lock.json": "{}", "server.js": express},
			"node", "/health", 4000, []string{"RUN npm ci", "npm prune", `CMD ["npm", "start"]`, "PORT=4000", "USER node"}},
		"node without scripts": {files{"package.json": `{"main":"./src/app.js"}`, "src/app.js": "http.createServer(f).listen(5000)"},
			"node", "", 5000, []string{"RUN npm install", `CMD ["node", "src/app.js"]`}},
		"node with index.js": {files{"package.json": `{"main":"gone.js"}`, "index.js": ""}, "node", "", 3000, []string{`CMD ["node", "index.js"]`}},
		"next with pnpm": {files{"package.json": `{"scripts":{"start":"next start","build":"next build"},"dependencies":{"next":"16"}}`, "pnpm-lock.yaml": "", "app/api/health/route.ts": "export function GET() {}"},
			"node", "/api/health", 3000, []string{"pnpm install --frozen-lockfile", "RUN npm run build", "pnpm prune --prod"}},
		"vite with yarn": {files{"package.json": `{"scripts":{"dev":"vite","build":"vite build"},"devDependencies":{"vite":"8"}}`, "yarn.lock": ""},
			"node", "/", 80, []string{"yarn install --frozen-lockfile", "/app/dist /usr/share/nginx/html", "try_files $uri $uri/ /index.html"}},
		"create react app": {files{"package.json": `{"scripts":{"start":"react-scripts start","build":"react-scripts build"},"dependencies":{"react-scripts":"5"}}`},
			"node", "/", 80, []string{"/app/build /usr/share"}},
		"vite with a server of its own": {files{"package.json": `{"scripts":{"start":"node server.js","build":"vite build"},"devDependencies":{"vite":"8"}}`, "server.js": express},
			"node", "/health", 4000, []string{"RUN npm run build", `CMD ["npm", "start"]`}},
		"fastapi": {files{"requirements.txt": "fastapi\nuvicorn[standard]\n", "src/main.py": "api = FastAPI(title='x')\n@api.get(\"/health\")\n"},
			"python", "/health", 8000, []string{"-r requirements.txt\n", `["uvicorn", "--host", "0.0.0.0", "--port", "8000", "src.main:api"]`}},
		"flask without a server": {files{"requirements.txt": "flask\n", "app.py": "app = Flask(__name__)\n"},
			"python", "", 8000, []string{"&& pip install --no-cache-dir gunicorn", `"0.0.0.0:8000", "app:app"]`}},
		"flask factory with uv": {files{"pyproject.toml": "", "uv.lock": "", "shop/__init__.py": "def create_app():\n  pass\n"},
			"python", "", 8000, []string{"uv sync --frozen --no-dev && uv pip install --no-cache gunicorn", `"shop:create_app()"]`}},
		"django": {files{"manage.py": "", "requirements.txt": "django\ngunicorn\n", "site1/wsgi.py": "application = 1", "site1/urls.py": "path('healthz/', f)"},
			"python", "/healthz/", 8000, []string{`"site1.wsgi"]`}},
		"django without a list":  {files{"manage.py": "", "site1/wsgi.py": "application = 1"}, "python", "", 8000, []string{"pip install --no-cache-dir django && pip install --no-cache-dir gunicorn"}},
		"python with poetry":     {files{"pyproject.toml": "", "poetry.lock": "", "main.py": "serve(port=7000)"}, "python", "", 7000, []string{"poetry install --only main --no-root", `["python", "main.py"]`}},
		"python with pyproject":  {files{"pyproject.toml": "", "server.py": ""}, "python", "", 8080, []string{"pip install --no-cache-dir .", `"server.py"]`}},
		"a page":                 {files{"index.html": "<h1>hi</h1>"}, "static", "/", 80, []string{"COPY . /usr/share/nginx/html", "rm -rf .git"}},
		"tests do not set ports": {files{"go.mod": "", "main.go": "package main\n", "main_test.go": "package main\nvar a = \":7777\"\n"}, "go", "", 8080, nil},
	} {
		t.Run(name, func(t *testing.T) {
			dir := appDir(t, tc.files)
			if out, err := runTokenCmd(t, initCmd(&Deps{}), dir, "--existing"); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			cfg := parseHero(t, readIn(t, dir, "hero.toml"))
			path := tc.health
			if path == "" {
				path = "/"
			}
			if cfg.App.Name != "shop" || cfg.Deploy.Port != tc.port || cfg.Deploy.HealthPath != path || (cfg.Deploy.HealthCheckType == "tcp") != (tc.health == "") {
				t.Errorf("hero.toml: %+v %+v", cfg.App, cfg.Deploy)
			}
			if d, _ := detectApp(dir); d.Lang != tc.lang {
				t.Errorf("language %q, want %q", d.Lang, tc.lang)
			}
			mustContain(t, "Dockerfile", readIn(t, dir, "Dockerfile"), tc.docker...)
			mustNotContain(t, "Dockerfile", readIn(t, dir, "Dockerfile"), "%!", "@PORT@", "\n\n\n")
			mustContain(t, ".dockerignore", readIn(t, dir, ".dockerignore"), "**/.env\n", ".git\n")
			// What it writes passes heroctl's own strict check.
			if _, err := runTokenCmd(t, validateCmd(&Deps{}), filepath.Join(dir, "hero.toml")); err != nil {
				t.Errorf("validate: %v", err)
			}
		})
	}
}

func TestInitExistingKeepsWhatIsThere(t *testing.T) {
	const docker = "FROM a\nEXPOSE 1111\nFROM b\nexpose 5555/tcp\n"
	for name, tc := range map[string]struct {
		files      files
		lang, from string
		port       int
	}{
		"only a Dockerfile":         {files{"Dockerfile": docker, "pom.xml": ""}, "docker", "EXPOSE in Dockerfile", 5555},
		"without EXPOSE":            {files{"Dockerfile": "FROM a\n"}, "docker", "a guess: the Dockerfile has no EXPOSE", 8080},
		"a page without EXPOSE":     {files{"Dockerfile": "FROM a\nEXPOSE $PORT\n", "index.html": ""}, "static", "a guess: the Dockerfile has no EXPOSE", 8080},
		"node, port in the source":  {files{"Dockerfile": "FROM a\n", "package.json": `{"scripts":{"start":"x"}}`, "a.js": "x.listen(4321)"}, "node", "a.js", 4321},
		"an app it cannot start":    {files{"Dockerfile": docker, "package.json": "{}"}, "docker", "EXPOSE in Dockerfile", 5555},
		"an impossible port number": {files{"Dockerfile": "FROM a\nEXPOSE 99999\n"}, "docker", "a guess: the Dockerfile has no EXPOSE", 8080},
	} {
		t.Run(name, func(t *testing.T) {
			dir := appDir(t, tc.files)
			r := newAppAPI(t).run(t, initCmd, "", dir, "--existing", "--project", "app", "--json")
			if r.err != nil {
				t.Fatal(r.err)
			}
			m := jsonObject(t, r.stdout)
			hasFields(t, m, map[string]any{"name": "shop", "lang": tc.lang, "project": "app", "files": []any{"hero.toml"}, "git_initialized": false})
			hasFields(t, m["detected"].(map[string]any), map[string]any{"dockerfile": "kept", "port": float64(tc.port), "port_source": tc.from, "health_path": nil, "health_source": nil})
			if readIn(t, dir, "Dockerfile") != tc.files["Dockerfile"] {
				t.Error("the Dockerfile was changed")
			}
			mustContain(t, "stderr", r.stderr, "Kept Dockerfile", "heroctl deploy --project app")
		})
	}

	dir := appDir(t, files{"index.html": "", ".dockerignore": "mine\n"})
	if _, err := runTokenCmd(t, initCmd(&Deps{}), dir, "--existing"); err != nil || readIn(t, dir, ".dockerignore") != "mine\n" {
		t.Errorf("the .dockerignore was changed: %v", err)
	}
	before := readIn(t, dir, "hero.toml")
	if _, err := runTokenCmd(t, initCmd(&Deps{}), dir, "--existing"); err == nil || !strings.Contains(err.Error(), "exists already") || readIn(t, dir, "hero.toml") != before {
		t.Errorf("a second run: %v", err)
	}
}

func TestInitExistingRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		files files
		args  []string
		want  string
	}{
		"nothing to find":     {files{"README.md": ""}, nil, "no app found here"},
		"a library":           {files{"go.mod": "", "x.go": "package x"}, nil, "no package main"},
		"several programs":    {files{"go.mod": "", "cmd/a/a.go": "package main", "cmd/b/b.go": "package main"}, nil, "cmd/a, cmd/b"},
		"a strange directory": {files{"go.mod": "", "cmd/a b/a.go": "package main"}, nil, "characters"},
		"broken package.json": {files{"package.json": "{"}, nil, "package.json"},
		"node without start":  {files{"package.json": "{}"}, nil, `no "start" script`},
		"typescript entry":    {files{"package.json": "{}", "index.ts": ""}, nil, `no "start" script`},
		"python without app":  {files{"requirements.txt": "", "lib.py": ""}, nil, "no program found to start"},
		"another language":    {files{"index.html": ""}, []string{"--lang", "go"}, "does not go with --lang"},
		"force":               {files{"index.html": ""}, []string{"--force"}, "does not go with --force"},
		"interactive":         {files{"index.html": ""}, []string{"-i"}, "does not go with --interactive"},
		"a bad project":       {files{"index.html": ""}, []string{"--project", "a b"}, "not a project name"},
	} {
		dir := appDir(t, tc.files)
		_, err := runTokenCmd(t, initCmd(&Deps{}), append([]string{dir, "--existing"}, tc.args...)...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
		if _, err := os.Stat(filepath.Join(dir, "hero.toml")); err == nil {
			t.Errorf("%s: wrote hero.toml", name)
		}
	}
	if _, err := runTokenCmd(t, initCmd(&Deps{}), filepath.Join(t.TempDir(), "none"), "--existing"); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Errorf("no such directory: %v", err)
	}
}

func TestInitExistingReportsWhatItWroteWhenItFails(t *testing.T) {
	dir := appDir(t, files{"index.html": ""})
	// A dangling link: the Dockerfile is not there, but its name is taken.
	if err := os.Symlink(filepath.Join(dir, "gone"), filepath.Join(dir, "Dockerfile")); err != nil {
		t.Fatal(err)
	}
	r := newAppAPI(t).run(t, initCmd, "", dir, "--existing", "--json")
	if r.err == nil {
		t.Fatal("no error")
	}
	m := jsonObject(t, r.stdout)
	hasFields(t, m, map[string]any{"files": []any{"hero.toml"}})
	if m["error"] == nil {
		t.Error("the result has no error")
	}
}

// The scan stays small and leaves out what is not the app.
func TestReadAppFilesSkips(t *testing.T) {
	dir := appDir(t, files{"a.js": "1", "deep/b.js": "2", "node_modules/x/c.js": "3", ".git/d.js": "4", "1/2/3/4/5/e.js": "5", "f.test.js": "6", "notes.md": "7",
		"big.js": strings.Repeat("x", detectMaxBytes+1)})
	a, err := readAppFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range a.source {
		got = append(got, f.rel)
	}
	if strings.Join(got, " ") != "a.js deep/b.js" {
		t.Errorf("read %v", got)
	}
	if _, err := readAppFiles(filepath.Join(dir, "none")); err == nil {
		t.Error("no error for a missing directory")
	}
}

func TestInitNamesTheWayForAnExistingApp(t *testing.T) {
	dir := appDir(t, files{"index.html": "mine"})
	if _, err := runTokenCmd(t, initCmd(&Deps{}), dir, "--no-git"); err == nil || !strings.Contains(err.Error(), "--existing") {
		t.Errorf("err = %v", err)
	}
}
