package cmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestAMissingHeroFileNamesTheWayOut(t *testing.T) {
	t.Chdir(t.TempDir())
	for name, args := range map[string][]string{"validate": {}, "estimate": {}, "a named file": {"sub/hero.toml"}} {
		c := validateCmd(&Deps{})
		if name == "estimate" {
			c = estimateCmd(&Deps{})
		}
		c.SetOut(&bytes.Buffer{})
		c.SetErr(&bytes.Buffer{})
		c.SetArgs(args)
		if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "hero.toml not found") || !strings.Contains(err.Error(), "heroctl init") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := missingHeroFile(errors.New("permission denied"), "hero.toml"); !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("another reason must stay: %v", err)
	}
}
