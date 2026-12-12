package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/toml"
	"github.com/Infra-Heroes/heroctl/internal/workspace"
)

func runInit(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out strings.Builder
	cmd := initCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err := cmd.Execute()
	return out.String(), err
}

func TestInitWritesEverythingForEveryLanguage(t *testing.T) {
	for _, lang := range initLanguages() {
		t.Run(lang, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "My_Shop App")
			if _, err := runInit(t, dir, "--lang", lang, "--no-git"); err != nil {
				t.Fatal(err)
			}
			for _, rel := range []string{
				"hero.toml", "Dockerfile", ".dockerignore", ".gitignore", "README.md",
				".pre-commit-config.yaml",
			} {
				if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
					t.Errorf("%s missing: %v", rel, err)
				}
			}
			raw, err := os.ReadFile(filepath.Join(dir, "hero.toml"))
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := toml.Parse(strings.NewReader(string(raw)))
			if err != nil {
				t.Fatalf("generated hero.toml is invalid: %v", err)
			}
			if cfg.App.Name != "my-shop-app" {
				t.Errorf("app name = %q, want my-shop-app (from the directory name)", cfg.App.Name)
			}
			readme, _ := os.ReadFile(filepath.Join(dir, "README.md"))
			if strings.Contains(string(readme), "@NAME@") {
				t.Error("a placeholder was left in README.md")
			}
			if _, err := os.Stat(filepath.Join(dir, ".github")); err == nil {
				t.Error("workflows were written without a project")
			}
		})
	}
}

func TestInitNeverOverwritesWithoutForce(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := runInit(t, dir, "--no-git")
	if err == nil || !strings.Contains(err.Error(), "README.md") {
		t.Fatalf("expected a refusal naming README.md, got %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "README.md")); string(got) != "mine" {
		t.Error("the existing file was changed")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "hero.toml")); statErr == nil {
		t.Error("half a setup was written")
	}
	if _, err := runInit(t, dir, "--no-git", "--force"); err != nil {
		t.Fatal(err)
	}
}

func TestInitRejectsBadInput(t *testing.T) {
	dir := t.TempDir()
	if _, err := runInit(t, dir, "--lang", "cobol", "--no-git"); err == nil {
		t.Error("an unknown language was accepted")
	}
	if _, err := runInit(t, dir, "--name", "Bad Name!", "--no-git"); err == nil {
		t.Error("a bad app name was accepted")
	}
}

func TestInitSafeName(t *testing.T) {
	cases := map[string]string{"My_Shop App": "my-shop-app", "--x--": "x", "": "my-app", "\u00c4\u00d6": "my-app", "a.b": "a-b"}
	for in, want := range cases {
		if got := initSafeName(in); got != want {
			t.Errorf("initSafeName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := initSafeName(strings.Repeat("a", 60)); len(got) != 40 {
		t.Errorf("long name not shortened: %d", len(got))
	}
}

func TestInitNeedsNoLogin(t *testing.T) {
	root := newRootCmd()
	cmd, _, err := root.Find([]string{"init"})
	if err != nil || cmd == nil {
		t.Fatal("init is not a command")
	}
	if needsAuth(cmd) {
		t.Error("init must work without a stored token")
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// noPlaceholders fails when any generated file still has an unfilled @TOKEN@.
func noPlaceholders(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.Contains(path, string(filepath.Separator)+".git"+string(filepath.Separator)) {
			return err
		}
		b, err := os.ReadFile(path) // #nosec G304 -- a temporary test directory
		if err != nil {
			return err
		}
		for _, ph := range []string{"@NAME@", "@PROJECT@", "@PROJECTNOTE@", "@PORT@", "@BRANCH@", "@IMAGE@"} {
			if strings.Contains(string(b), ph) {
				t.Errorf("%s still has %s", path, ph)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInitWithProjectTargetsItAndKeepsTheAppName(t *testing.T) {
	for _, lang := range initLanguages() {
		t.Run(lang, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "my-app")
			out, err := runInit(t, dir, "--project", "playground", "--lang", lang, "--no-git")
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := toml.Parse(strings.NewReader(readFile(t, filepath.Join(dir, "hero.toml"))))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.App.Name != "my-app" {
				t.Errorf("app name = %q, want my-app", cfg.App.Name)
			}
			if strings.Contains(readFile(t, filepath.Join(dir, "hero.toml")), "playground") {
				t.Error("the project leaked into hero.toml")
			}
			for _, wf := range []string{"deploy.yml", "preview.yml"} {
				y := readFile(t, filepath.Join(dir, ".github", "workflows", wf))
				if !strings.Contains(y, "project: playground\n") || strings.Contains(y, "project: my-app") {
					t.Errorf("%s does not target playground:\n%s", wf, y)
				}
			}
			readme := readFile(t, filepath.Join(dir, "README.md"))
			for _, want := range []string{
				"heroctl deploy --project playground",
				"heroctl tokens create --name github --scope deploy --project playground",
				"gh secret set HERO_TOKEN",
			} {
				if !strings.Contains(readme, want) {
					t.Errorf("README lacks %q", want)
				}
			}
			// `ci github` would refuse over the workflows that are already there.
			if strings.Contains(readme, "heroctl ci github") || strings.Contains(readme, "<project>") {
				t.Error("README suggests a command that fails or a placeholder")
			}
			if !strings.Contains(out, "heroctl deploy --project playground") || strings.Contains(out, "<project>") {
				t.Errorf("stdout: %s", out)
			}
			noPlaceholders(t, dir)
		})
	}
}

func TestInitWithoutProjectWritesNoWorkflows(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my-app")
	out, err := runInit(t, dir, "--no-git")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".github")); err == nil {
		t.Error(".github was written without a project")
	}
	readme := readFile(t, filepath.Join(dir, "README.md"))
	for name, text := range map[string]string{"README": readme, "stdout": out} {
		if !strings.Contains(text, "heroctl deploy --project <project>") {
			t.Errorf("%s lacks the deploy command with <project>:\n%s", name, text)
		}
		if !strings.Contains(text, "existing Infra-Heroes project") || !strings.Contains(text, "heroctl projects list") {
			t.Errorf("%s does not explain <project>", name)
		}
	}
	if !strings.Contains(readme, "heroctl ci github --project <project> --preview") {
		t.Error("README lacks the CI generator command")
	}
	if strings.Contains(readme, "my-app --preview") || strings.Contains(readme, "--project my-app") {
		t.Error("the app name is used as the project")
	}
	noPlaceholders(t, dir)
}

func TestInitRejectsABadProjectBeforeWriting(t *testing.T) {
	for _, bad := range []string{"bad project", "x\ny: z", "-lead", "a:b", "$(id)"} {
		dir := filepath.Join(t.TempDir(), "app")
		_, err := runInit(t, dir, "--project", bad, "--no-git")
		if err == nil || !strings.Contains(err.Error(), "--project") {
			t.Errorf("--project %q: want a clear error, got %v", bad, err)
		}
		if _, statErr := os.Stat(dir); statErr == nil {
			t.Errorf("--project %q: something was written", bad)
		}
	}
}

func TestInitWithoutProjectLeavesExistingWorkflowsAlone(t *testing.T) {
	dir := t.TempDir()
	wf := filepath.Join(dir, ".github", "workflows")
	if err := os.MkdirAll(wf, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"deploy.yml", "preview.yml"} {
		if err := os.WriteFile(filepath.Join(wf, f), []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runInit(t, dir, "--no-git"); err != nil {
		t.Fatalf("existing workflows must not count as clashes without a project: %v", err)
	}
	for _, f := range []string{"deploy.yml", "preview.yml"} {
		if got := readFile(t, filepath.Join(wf, f)); got != "mine" {
			t.Errorf("%s was changed: %q", f, got)
		}
	}
	// With a project they are part of the starter and protected like any other file.
	if err := os.MkdirAll(filepath.Join(dir, "existing", ".github", "workflows"), 0o750); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, "existing", ".github", "workflows", "deploy.yml")
	if err := os.WriteFile(keep, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := runInit(t, filepath.Join(dir, "existing"), "--project", "playground", "--no-git")
	if err == nil || !strings.Contains(err.Error(), "deploy.yml") {
		t.Fatalf("expected a refusal naming deploy.yml, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "existing", "hero.toml")); statErr == nil {
		t.Error("half a setup was written")
	}
	if got := readFile(t, keep); got != "mine" {
		t.Error("the existing workflow was changed")
	}
	if _, err := runInit(t, filepath.Join(dir, "existing"), "--project", "playground", "--no-git", "--force"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readFile(t, keep), "project: playground") {
		t.Error("--force did not overwrite the workflow")
	}
}

func TestInitIgnoresTheWorkspaceProject(t *testing.T) {
	d := t.TempDir()
	old := workspace.Dir
	workspace.Dir = func() (string, error) { return d, nil }
	t.Cleanup(func() { workspace.Dir = old })
	f, _ := workspace.Load()
	f.Workspaces["acme"] = workspace.Workspace{Project: "hidden"}
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERO_WORKSPACE", "acme")

	dir := filepath.Join(t.TempDir(), "my-app")
	out, err := runWS(t, "init", dir, "--no-git")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".github")); err == nil {
		t.Error("the workspace project produced workflows")
	}
	if !strings.Contains(out, "heroctl deploy --project <project>") || strings.Contains(out, "hidden") {
		t.Errorf("stdout: %s", out)
	}
	if strings.Contains(readFile(t, filepath.Join(dir, "README.md")), "hidden") {
		t.Error("the workspace project reached the README")
	}

	// An explicit --project still counts.
	dir2 := filepath.Join(t.TempDir(), "other-app")
	if _, err := runWS(t, "init", dir2, "--no-git", "--project", "playground"); err != nil {
		t.Fatal(err)
	}
	if y := readFile(t, filepath.Join(dir2, ".github", "workflows", "deploy.yml")); !strings.Contains(y, "project: playground") {
		t.Errorf("explicit project lost:\n%s", y)
	}

	// Other commands still take the workspace project.
	cmd := findCmd(t, newRootCmd(), "secrets", "list")
	if _, err := activateWorkspace(cmd, ""); err != nil {
		t.Fatal(err)
	}
	if got := cmd.Flags().Lookup("project").Value.String(); got != "hidden" {
		t.Errorf("secrets list project = %q, want the workspace project", got)
	}
}

// The starter is copied into an image and read there by a non-root user (nginx, USER
// node, USER app), so every file must be world-readable whatever the umask.
func TestInitFilesAreReadableByTheImageUser(t *testing.T) {
	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })

	for _, lang := range initLanguages() {
		t.Run(lang, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "app")
			if _, err := runInit(t, dir, "--lang", lang, "--project", "playground", "--no-git"); err != nil {
				t.Fatal(err)
			}
			n := 0
			err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				n++
				info, err := d.Info()
				if err != nil {
					return err
				}
				if got := info.Mode().Perm(); got != 0o644 {
					t.Errorf("%s has mode %o, want 644", path, got)
				}
				return nil
			})
			if err != nil || n == 0 {
				t.Fatalf("walk: %v (%d files)", err, n)
			}
		})
	}
}

func TestInitForceRepairsTheModeOfAnOldStarter(t *testing.T) {
	dir := t.TempDir()
	if _, err := runInit(t, dir, "--no-git"); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"index.html", "hero.toml"} {
		if err := os.Chmod(filepath.Join(dir, f), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runInit(t, dir, "--no-git", "--force"); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"index.html", "hero.toml"} {
		info, err := os.Stat(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o644 {
			t.Errorf("%s has mode %o after --force, want 644", f, got)
		}
	}
}

func TestInitAgentStarters(t *testing.T) {
	for lang, key := range map[string]string{"agent-anthropic": "ANTHROPIC_API_KEY", "agent-openai": "OPENAI_API_KEY", "agent-langgraph": "ANTHROPIC_API_KEY"} {
		t.Run(lang, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "helper")
			if _, err := runInit(t, dir, "--lang", lang, "--project", "bots", "--no-git"); err != nil {
				t.Fatal(err)
			}
			read := func(rel string) string {
				b, err := os.ReadFile(filepath.Join(dir, rel))
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
			cfg, err := toml.Parse(strings.NewReader(read("hero.toml")))
			if err != nil {
				t.Fatal(err)
			}
			// The model key and the webhook secret come from project secrets, and
			// the agent sleeps while nothing happens.
			if cfg.Env[key] != "secret:"+key || cfg.Env["WEBHOOK_SECRET"] != "secret:WEBHOOK_SECRET" {
				t.Errorf("env = %v", cfg.Env)
			}
			if !cfg.Deploy.ScaleToZero || cfg.Deploy.Port != 8080 || cfg.Deploy.HealthPath != "/healthz" {
				t.Errorf("deploy = %+v", cfg.Deploy)
			}
			server := read("server.py")
			for _, want := range []string{"hmac.compare_digest", "X-Hero-Signature", `if not secret`, "/webhook", `sys.argv[1] == "run"`} {
				if !strings.Contains(server, want) {
					t.Errorf("server.py misses %q", want)
				}
			}
			for _, rel := range []string{"agent.py", "requirements.txt", "Dockerfile", "README.md"} {
				if strings.Contains(read(rel), "@NAME@") || strings.Contains(read(rel), "@PROJECT") {
					t.Errorf("placeholder left in %s", rel)
				}
			}
			if !strings.Contains(read("Dockerfile"), "USER agent") {
				t.Error("the agent runs as root")
			}
			readme := read("README.md")
			if !strings.Contains(readme, "heroctl secrets set "+key+" --project bots") || !strings.Contains(readme, "heroctl agents approval helper on") {
				t.Errorf("README: %s", readme)
			}
			for _, line := range strings.Split(read("requirements.txt"), "\n") {
				if line != "" && !strings.Contains(line, "==") {
					t.Errorf("unpinned requirement %q", line)
				}
			}
		})
	}
}

// runtimeImage is the image of a Dockerfile's last stage, the one the app runs in.
func runtimeImage(dockerfile string) string {
	image := ""
	for _, line := range strings.Split(dockerfile, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.EqualFold(fields[0], "FROM") {
			image = fields[1]
		}
	}
	return image
}

// The platform starts every MicroVM with a /bin/sh init script that also needs
// mount, sleep and poweroff. A runtime image without a shell (distroless,
// scratch) never starts: the VM ends after a few seconds with exit code 0.
func TestInitRuntimeImagesHaveAShell(t *testing.T) {
	dockerfiles := map[string]string{"agent": agentDockerfile}
	for lang, tpl := range initTemplates {
		dockerfiles[lang] = tpl.dockerfile
	}
	for name, df := range dockerfiles {
		image := runtimeImage(df)
		if image == "" {
			t.Errorf("%s: no FROM line", name)
			continue
		}
		if image == "scratch" || strings.Contains(image, "distroless") {
			t.Errorf("%s: runtime image %q has no /bin/sh, the MicroVM init cannot run", name, image)
		}
	}
}

func TestRuntimeImageTakesTheLastStage(t *testing.T) {
	df := "FROM golang:1.26-alpine AS build\nRUN x\n\nfrom alpine:3.22\n"
	if got := runtimeImage(df); got != "alpine:3.22" {
		t.Fatalf("runtimeImage = %q, want alpine:3.22", got)
	}
}
