package cmd

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func networkCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "network",
		Short: "Allow or deny outbound connections of a project",
		Long: `Every app, database and sandbox of a project shares one outbound network.
A list of destinations decides where it may connect:

  allow  only the listed destinations (and the platform's private ranges)
  deny   everything except the listed destinations
  off    no list: everything (the list is kept)

A destination is an IP address, a network or a hostname, optionally with a
port and a protocol:

  api.openai.com:443        hostname, port 443, TCP and UDP
  203.0.113.0/24            a network, every port
  1.1.1.1:53/udp            one address, one port, UDP only
  [2001:db8::/32]:443       IPv6 in brackets when a port follows

Hostnames are looked up when the list is saved and every few minutes after.

  heroctl network show --project my-project
  heroctl network set --project my-project --mode allow --rule api.openai.com:443 --rule 10.0.0.0/8
  heroctl network add --project my-project pypi.org:443
  heroctl network remove --project my-project pypi.org:443
  heroctl network set --project my-project --mode off

Requests from the internet to public apps are not affected; keep an app off
the internet with private = true in hero.toml. The operator can also block a
project as a whole; "show" says so.`,
	}
	cmd.AddCommand(networkShowCmd(deps), networkSetCmd(deps), networkEditCmd(deps, true), networkEditCmd(deps, false))
	return cmd
}

// parseRule reads "target[:port][/tcp|/udp]".
func parseRule(s string) (client.EgressRule, error) {
	s = strings.TrimSpace(s)
	var r client.EgressRule
	if _, rest, isURL := strings.Cut(s, "://"); isURL {
		host, _, _ := strings.Cut(rest, "/")
		return r, fmt.Errorf("%q is a web address: give the host and the port, for example %s:443", s, host)
	}
	for _, p := range []string{"tcp", "udp"} {
		if strings.HasSuffix(strings.ToLower(s), "/"+p) {
			r.Proto, s = p, s[:len(s)-len(p)-1]
		}
	}
	host, port := s, ""
	switch {
	case strings.HasPrefix(s, "["):
		end := strings.Index(s, "]")
		if end < 0 {
			return r, fmt.Errorf("%q: missing ]", s)
		}
		host, port = s[1:end], strings.TrimPrefix(s[end+1:], ":")
	case strings.Count(s, ":") == 1:
		i := strings.LastIndex(s, ":")
		host, port = s[:i], s[i+1:]
	}
	if host == "" {
		return r, fmt.Errorf("%q: no destination", s)
	}
	r.Target = host
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return r, fmt.Errorf("%q: port must be 1 to 65535", s)
		}
		r.Port = n
	}
	return r, nil
}

// formatRule writes a rule the way parseRule reads it.
func formatRule(r client.EgressRule) string {
	s := r.Target
	if r.Port != 0 {
		if strings.Contains(s, ":") {
			s = "[" + s + "]"
		}
		s += ":" + strconv.Itoa(r.Port)
	}
	if r.Proto != "" {
		s += "/" + r.Proto
	}
	return s
}

func parseRules(in []string) ([]client.EgressRule, error) {
	out := make([]client.EgressRule, 0, len(in))
	for _, s := range in {
		r, err := parseRule(s)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func networkShowCmd(deps *Deps) *cobra.Command {
	var projectName string
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Show the project's outbound list",
		Long: longWithJSON("Show the project's outbound list.",
			`one object, the saved state: project, mode (allow, deny or off), blocked_by_operator, rules. Each rule:
target, proto (tcp or udp, null for both), port (null for every port), addresses (what a hostname
resolved to, [] when none), stale (the addresses are the last known ones, the lookup failed).`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			e, err := deps.Client.GetProjectEgress(ctx, project.ID)
			if err != nil {
				return fmt.Errorf("get network: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, newEgressJSON(e))
			}
			printEgress(cmd.OutOrStdout(), e)
			return nil
		},
	}
	projectFlag(cmd, &projectName)
	return markJSON(cmd)
}

func networkSetCmd(deps *Deps) *cobra.Command {
	var projectName, mode string
	var rules []string
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Replace the project's outbound list",
		Long: longWithJSON("Replace the project's outbound list.",
			`one object, the saved state: project, mode (allow, deny or off), blocked_by_operator, rules. Each rule:
target, proto (tcp or udp, null for both), port (null for every port), addresses (what a hostname
resolved to, [] when none), stale (the addresses are the last known ones, the lookup failed).`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			parsed, err := parseRules(rules)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			if !cmd.Flags().Changed("rule") && mode == "off" {
				// Switching off keeps the list as it is.
				cur, err := deps.Client.GetProjectEgress(ctx, project.ID)
				if err != nil {
					return fmt.Errorf("get network: %w", err)
				}
				parsed = cur.Rules
			}
			return saveEgress(cmd, deps, project.ID, mode, parsed)
		},
	}
	projectFlag(cmd, &projectName)
	cmd.Flags().StringVar(&mode, "mode", "", "allow, deny or off (required)")
	cmd.Flags().StringArrayVar(&rules, "rule", nil, "A destination, e.g. api.openai.com:443 or 10.0.0.0/8 (repeatable)")
	_ = cmd.MarkFlagRequired("mode")
	return markJSON(cmd)
}

// networkEditCmd adds rules to, or removes them from, the list, keeping the mode.
func networkEditCmd(deps *Deps, add bool) *cobra.Command {
	var projectName string
	use, short := "remove <rule>...", "Remove destinations from the list"
	if add {
		use, short = "add <rule>...", "Add destinations to the list"
	}
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Long: longWithJSON(short+".", `one object, the saved state: project, mode (allow, deny or off), blocked_by_operator, rules. Each rule:
target, proto (tcp or udp, null for both), port (null for every port), addresses (what a hostname
resolved to, [] when none), stale (the addresses are the last known ones, the lookup failed).`),
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			given, err := parseRules(args)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			cur, err := deps.Client.GetProjectEgress(ctx, project.ID)
			if err != nil {
				return fmt.Errorf("get network: %w", err)
			}
			rules := editRules(cur.Rules, given, add)
			if !add && len(rules) == len(cur.Rules) {
				return fmt.Errorf("none of these is on the list")
			}
			return saveEgress(cmd, deps, project.ID, cur.Mode, rules)
		},
	}
	projectFlag(cmd, &projectName)
	return markJSON(cmd)
}

func editRules(cur, given []client.EgressRule, add bool) []client.EgressRule {
	key := func(r client.EgressRule) string {
		return formatRule(client.EgressRule{Target: strings.ToLower(r.Target), Proto: r.Proto, Port: r.Port})
	}
	have := map[string]bool{}
	for _, r := range given {
		have[key(r)] = true
	}
	out := make([]client.EgressRule, 0, len(cur)+len(given))
	for _, r := range cur {
		if add || !have[key(r)] {
			out = append(out, r)
		}
		delete(have, key(r))
	}
	if add {
		for _, r := range given {
			if have[key(r)] {
				out = append(out, r)
				delete(have, key(r))
			}
		}
	}
	return out
}

func saveEgress(cmd *cobra.Command, deps *Deps, projectID, mode string, rules []client.EgressRule) error {
	e, err := deps.Client.SetProjectEgress(cmd.Context(), projectID, mode, rules)
	if err != nil {
		return fmt.Errorf("set network: %w", err)
	}
	if jsonMode(cmd) {
		return writeJSON(cmd, newEgressJSON(e))
	}
	printEgress(cmd.OutOrStdout(), e)
	return nil
}

// egressJSON is the result of every network command: the saved state.
type egressJSON struct {
	Project           string           `json:"project"`
	Mode              string           `json:"mode"`
	BlockedByOperator bool             `json:"blocked_by_operator"`
	Rules             []egressRuleJSON `json:"rules"`
}

type egressRuleJSON struct {
	Target    string   `json:"target"`
	Proto     *string  `json:"proto"`
	Port      *int     `json:"port"`
	Addresses []string `json:"addresses"`
	Stale     bool     `json:"stale"`
}

func newEgressJSON(e *client.ProjectEgress) egressJSON {
	out := egressJSON{Project: e.Project, Mode: e.Mode, BlockedByOperator: e.BlockedByOperator, Rules: make([]egressRuleJSON, 0, len(e.Rules))}
	for _, r := range e.Rules {
		rule := egressRuleJSON{Target: r.Target, Proto: strOrNil(r.Proto), Addresses: append([]string{}, r.Addresses...), Stale: r.Stale}
		if r.Port != 0 {
			port := r.Port
			rule.Port = &port
		}
		out.Rules = append(out.Rules, rule)
	}
	return out
}

var modeText = map[string]string{
	"off":   "off: every destination is allowed",
	"allow": "allow: only the destinations below",
	"deny":  "deny: every destination except those below",
}

func printEgress(out io.Writer, e *client.ProjectEgress) {
	_, _ = fmt.Fprintf(out, "Project:  %s\n", e.Project)
	if e.BlockedByOperator {
		_, _ = fmt.Fprintln(out, "Outbound: blocked by the operator; contact support to lift it")
	}
	mode := modeText[e.Mode]
	if mode == "" {
		mode = e.Mode
	}
	_, _ = fmt.Fprintf(out, "List:     %s\n", mode)
	if len(e.Rules) == 0 {
		_, _ = fmt.Fprintln(out, "          (no destinations)")
		return
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "\nDESTINATION\tADDRESSES")
	for _, r := range e.Rules {
		addrs := strings.Join(r.Addresses, ", ")
		if r.Stale {
			addrs += " (last known; lookup failed)"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\n", formatRule(r), addrs)
	}
	_ = tw.Flush()
}
