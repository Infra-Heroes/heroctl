package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/toml"
)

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
