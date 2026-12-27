package cmd

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const bareDomainToml = `[app]
name = "web"
custom_domains = ["example.org", "www.example.org"]

[deploy]
port = 8080
health_path = "/"
`

func validateOutput(t *testing.T, dir string) string {
	t.Helper()
	r := runUnder(t, t.Context(), validateCmd(&Deps{}), "", "validate", filepath.Join(dir, "hero.toml"))
	if r.err != nil {
		t.Fatal(r.err)
	}
	return r.stderr
}

func TestValidateWarnsLikeDeployDoes(t *testing.T) {
	dir := t.TempDir()
	writeHeroToml(t, dir, bareDomainToml)
	got := validateOutput(t, dir)
	if strings.Count(got, "is a bare domain") != 1 || !strings.Contains(got, "Warning: example.org is a bare domain") {
		t.Errorf("bare domain: %q", got)
	}
	if !strings.Contains(got, "no Dockerfile next to") {
		t.Errorf("missing Dockerfile: %q", got)
	}
	for _, name := range []string{"Dockerfile", "Containerfile"} {
		other := t.TempDir()
		writeHeroToml(t, other, bareDomainToml)
		if err := os.WriteFile(filepath.Join(other, name), []byte("FROM scratch\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := validateOutput(t, other); strings.Contains(got, "no Dockerfile") {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestDeployWithoutADockerfileSaysHowToGoOn(t *testing.T) {
	t.Chdir(t.TempDir())
	_, err := deployImage(context.Background(), io.Discard, &Deps{}, "", "acme", "default")
	if err == nil || !strings.Contains(err.Error(), "no Dockerfile") || !strings.Contains(err.Error(), "--image") {
		t.Errorf("err = %v", err)
	}
}

func TestMissingContainerEngineSaysHowToGoOn(t *testing.T) {
	for _, want := range []string{"neither docker nor podman", "https://", "--image"} {
		if !strings.Contains(errNoContainerEngine.Error(), want) {
			t.Errorf("message lacks %q", want)
		}
	}
}

func TestExpiryLabel(t *testing.T) {
	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	for in, want := range map[string]string{
		"2026-11-24T10:00:00Z": "2026-11-24T10:00:00Z (expired)",
		"2026-12-28T10:00:00Z": "2026-12-28T10:00:00Z",
		"":                     "",
	} {
		if got := expiryLabel(in, now); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
