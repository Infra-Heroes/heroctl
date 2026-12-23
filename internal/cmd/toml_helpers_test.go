package cmd

import (
	"strings"
	"testing"

	"github.com/Infra-Heroes/heroctl/internal/toml"
)

func parseTOML(t *testing.T, s string) *toml.HeroConfig {
	t.Helper()
	cfg, err := toml.Parse(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

const shopTOML = `
[app]
name = "shop"
custom_domains = ["shop.example.com"]

[deploy]
cpu = 1
memory_mb = 256
port = 8080
health_path = "/"

[[volumes]]
name = "uploads"
mount = "/data"

[[databases]]
name = "db"
engine = "postgres"
`
