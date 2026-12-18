package cmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// writeHeroToml puts a hero.toml in the scratch folder and works there.
func scratchWithToml(body string) func(*testing.T, *appAPI) {
	return func(t *testing.T, a *appAPI) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(a.dir, "hero.toml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Chdir(a.dir)
	}
}

// githubSecrets is what the stub of "gh secret set" was given.
type githubSecrets struct {
	name, value string
	calls       int
	fail        error
}

// stubGitHubSecret replaces setGitHubSecret for the test.
func stubGitHubSecret(t *testing.T, fail error) *githubSecrets {
	t.Helper()
	g := &githubSecrets{fail: fail}
	old := setGitHubSecret
	setGitHubSecret = func(_ context.Context, name, value string) error {
		g.calls++
		g.name, g.value = name, value
		return g.fail
	}
	t.Cleanup(func() { setGitHubSecret = old })
	return g
}

func localCases() []jsonCase {
	return []jsonCase{
		{
			name: "validate", root: noDeps(validateCmd), setup: scratchWithToml(webToml), noFail: true,
			keys:   ks("file", "valid", "app_name", "errors"),
			fields: map[string]any{"file": "hero.toml", "valid": true, "app_name": "web", "errors": []any{}},
		},
		{
			name: "version", root: noDeps(versionCmd), noFail: true,
			keys: ks("version"), fields: map[string]any{"version": "dev"},
		},
		{
			name: "init", root: noDeps(initCmd), noFail: true,
			args:   []string{"--lang", "go", "--project", "app", "--name", "shop", "--no-git"},
			setup:  inScratch,
			keys:   ks("name", "lang", "directory", "project", "files", "git_initialized"),
			fields: map[string]any{"name": "shop", "lang": "go", "directory": "{tmp}", "project": "app", "git_initialized": false},
		},
		{
			name: "ci github", root: ciCmd, args: []string{"github", "--project", "app"}, noFail: true,
			setup: scratchWithToml(shopTOML),
			keys:  ks("project", "branch", "image", "preview", "files", "secret_set", "secret_name", "token_id", "token_name", "token_project_id"),
			fields: map[string]any{"project": "app", "branch": "main", "image": nil, "preview": false,
				"files": []any{".github/workflows/deploy.yml"}, "secret_set": false, "secret_name": nil, "token_id": nil, "token_name": nil, "token_project_id": nil},
		},
		{
			name: "ci github set-secret", root: ciCmd,
			args: []string{"github", "--project", "app", "--branch", "release", "--preview", "--image", "nginx:1.31", "--set-secret"},
			setup: func(t *testing.T, a *appAPI) {
				scratchWithToml(shopTOML)(t, a)
				stubGitHubSecret(t, nil)
				a.on("POST /api/v1/tokens", map[string]any{"id": "tok-1", "name": "github-x", "scope": "deploy", "token": secretPAT, "project_id": "proj-1"})
			},
			keys: ks("project", "branch", "image", "preview", "files", "secret_set", "secret_name", "token_id", "token_name", "token_project_id"),
			fields: map[string]any{"project": "app", "branch": "release", "image": "nginx:1.31", "preview": true,
				"files":      []any{".github/workflows/deploy.yml", ".github/workflows/preview.yml"},
				"secret_set": true, "secret_name": "HERO_TOKEN", "token_id": "tok-1", "token_name": "github-x", "token_project_id": "proj-1"},
			changes: []string{"POST /api/v1/tokens"},
		},
	}
}

func workspaceCases() []jsonCase {
	acme := map[string]any{"name": "acme", "active": true, "project": "shop", "server": "https://api.acme.test", "login": true}
	return []jsonCase{
		{
			name: "workspace list", root: noDeps(workspaceCmd), args: []string{"list"}, setup: withWorkspaces, noFail: true,
			array: true, items: 2, keys: workspaceKeys, fields: acme,
		},
		{
			name: "workspace current", root: noDeps(workspaceCmd), args: []string{"current"}, setup: withWorkspaces, noFail: true,
			keys: workspaceKeys, fields: acme,
		},
		{
			name: "workspace create", root: noDeps(workspaceCmd), args: []string{"create", "beta", "--project", "p", "--use"}, setup: withWorkspaces, noFail: true,
			keys:   workspaceKeys,
			fields: map[string]any{"name": "beta", "active": true, "project": "p", "server": nil, "login": false},
		},
		{
			name: "workspace use", root: noDeps(workspaceCmd), args: []string{"use", "default"}, setup: withWorkspaces, noFail: true,
			keys:   workspaceKeys,
			fields: map[string]any{"name": "default", "active": true, "project": nil, "server": nil, "login": false},
		},
		{
			name: "workspace set", root: noDeps(workspaceCmd), args: []string{"set", "acme", "--project", "other"}, setup: withWorkspaces, noFail: true,
			keys:   workspaceKeys,
			fields: map[string]any{"name": "acme", "active": true, "project": "other", "server": "https://api.acme.test", "login": true},
		},
		{
			name: "workspace delete", root: noDeps(workspaceCmd), args: []string{"delete", "acme"}, setup: withWorkspaces, noFail: true,
			keys: ks("name", "deleted"), fields: map[string]any{"name": "acme", "deleted": true},
		},
	}
}
