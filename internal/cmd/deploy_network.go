package cmd

import (
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// networkRules checks the [network] rules of hero.toml before anything is
// built, so a typo fails the deploy at once.
func networkRules(n *toml.NetworkConfig) ([]client.EgressRule, error) {
	if n == nil {
		return nil, nil
	}
	rules, err := parseRules(n.Rules)
	if err != nil {
		return nil, fmt.Errorf("hero.toml [network]: %w", err)
	}
	return rules, nil
}

// applyNetwork sets the project's outbound list from hero.toml. The list
// belongs to the project, so it says so when the deploy replaces a different
// one: the last deploy with a [network] section wins.
func applyNetwork(ctx context.Context, deps *Deps, w io.Writer, projectID, projectName string, n *toml.NetworkConfig, rules []client.EgressRule) error {
	if n == nil {
		return nil
	}
	cur, err := deps.Client.GetProjectEgress(ctx, projectID)
	if err != nil {
		return fmt.Errorf("get network: %w", err)
	}
	want := make([]string, len(rules))
	for i, r := range rules {
		want[i] = formatRule(r)
	}
	have := make([]string, len(cur.Rules))
	for i, r := range cur.Rules {
		have[i] = formatRule(r)
	}
	if cur.Mode == n.Mode && slices.Equal(have, want) {
		_, _ = fmt.Fprintf(w, "Network: unchanged (%s, %d rules).\n", n.Mode, len(rules))
		return nil
	}
	if cur.Mode != "off" || len(cur.Rules) > 0 {
		_, _ = fmt.Fprintf(w, "Warning: hero.toml [network] replaces the outbound list of project %q (was %s, %d rules); it applies to every app in the project.\n",
			projectName, cur.Mode, len(cur.Rules))
	}
	if _, err := deps.Client.SetProjectEgress(ctx, projectID, n.Mode, rules); err != nil {
		return fmt.Errorf("set network: %w", err)
	}
	_, _ = fmt.Fprintf(w, "Network: %s, %d rules.\n", n.Mode, len(rules))
	return nil
}
