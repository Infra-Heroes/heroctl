package cmd

import (
	"io"
	"strings"
	"testing"
)

func TestDeployConfigSendsTheDomainsOfHeroToml(t *testing.T) {
	const rest = "[deploy]\nhealth_path = \"/\"\n"
	for name, c := range map[string]struct {
		line, want string
		sent       bool
	}{
		"no key keeps them":          {"", "", false},
		"an empty list removes them": {"custom_domains = []\n", "", true},
		"a list replaces them":       {"custom_domains = [\"www.example.com\", \"shop.example.com\"]\n", "www.example.com,shop.example.com", true},
	} {
		writeToml(t, "[app]\nname = \"web\"\n"+c.line+rest)
		cfg, _, err := loadDeployConfig(io.Discard, deployOptions{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, sent := cfg.Labels[labelCustomDomains]; got != c.want || sent != c.sent {
			t.Errorf("%s: %q, sent %t", name, got, sent)
		}
	}
}

func TestDryRunRemovesTheDomains(t *testing.T) {
	const body = "[app]\nname = \"web\"\ncustom_domains = []\n[deploy]\nhealth_path = \"/\"\n"
	for has, shown := range map[string]bool{"www.example.com": true, "": false} {
		a := planAPI(t)
		a.on("GET "+projPath+"/deployments/web", map[string]any{"id": "dep-2", "app_name": "web", "status": "running", "image": "img:2",
			"cpu": 1, "memory_mb": 512, "port": 8080, "health_path": "/", "health_check_type": "http", "labels": map[string]any{labelCustomDomains: has}})
		r := dryRun(t, a, body)
		if r.err != nil {
			t.Fatal(r.err)
		}
		got := strings.Join(strings.Fields(r.stdout), " ")
		if strings.Contains(got, "- custom domains www.example.com") != shown || strings.Contains(got, "+ custom domains") {
			t.Errorf("domains %q:\n%s", has, r.stdout)
		}
	}
}
