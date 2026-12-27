package cmd

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

func domainsCmd(deps *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "domains",
		Short: "Bring your own domain: the DNS records and the ownership check",
		Long: `Bring your own domain in three steps.

1. Point it at the platform with a CNAME (a subdomain such as www.example.org,
   not the bare example.org: an apex cannot be a CNAME, and an A record would
   pin the load balancer's IP):

     www.example.org   CNAME   ingress.infra-heroes.de.

   Mind the dot at the end: without it many DNS providers append the zone.

2. List it in hero.toml: custom_domains = ["www.example.org"]. The certificate
   comes from Let's Encrypt on its own; the platform answers its check on
   port 80 (HTTP-01).

3. Optional, and recommended: prove that you control it. Set verify_domains =
   true under [app]; a deploy then requires a TXT record for every domain:

     _hero-challenge.<domain>   TXT   hero-verification=<token>

To remove a domain, take it out of the list and deploy; custom_domains = []
removes all of them. A hero.toml without custom_domains and without [labels] keeps the ones the app has.

'heroctl domains challenge' shows both records, 'heroctl domains verify' checks
the TXT record and where the CNAME points. The TXT record only proves
ownership; Let's Encrypt does not read it.`,
	}
	cmd.AddCommand(domainsListCmd(deps), domainsChallengeCmd(deps), domainsVerifyCmd(deps))
	return cmd
}

func domainsChallengeCmd(deps *Deps) *cobra.Command {
	var projectName string
	cmd := &cobra.Command{
		Use:   "challenge <domain>",
		Short: "Show the TXT record that proves you control a domain",
		Long:  longWithJSON("Show the TXT record that proves you control a domain.", challengeJSONHelp),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			c, err := deps.Client.DomainChallenge(ctx, project.ID, args[0])
			if err != nil {
				return fmt.Errorf("domain challenge: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, newChallengeJSON(c, projectName))
			}
			printChallenge(cmd.OutOrStdout(), c, projectName)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	return markJSON(cmd)
}

func domainsVerifyCmd(deps *Deps) *cobra.Command {
	var projectName string
	cmd := &cobra.Command{
		Use:   "verify <domain>",
		Short: "Check the TXT record and the CNAME of a domain now",
		Long:  longWithJSON("Check the TXT record and the CNAME of a domain now.", verifyJSONHelp),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			project, err := resolveProject(ctx, deps, projectName)
			if err != nil {
				return err
			}
			c, err := deps.Client.VerifyDomain(ctx, project.ID, args[0])
			if err != nil {
				return fmt.Errorf("verify domain: %w", err)
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, domainVerifiedJSON{challengeJSON: newChallengeJSON(c, projectName), CNAME: newCNAMEJSON(checkCNAME(ctx, args[0]))})
			}
			out := cmd.OutOrStdout()
			printChallenge(out, c, projectName)
			printCNAMECheck(ctx, out, args[0])
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	return markJSON(cmd)
}

// IngressHost is where every custom domain points, by CNAME.
const IngressHost = "ingress.infra-heroes.de."

// lookupCNAME is the resolver, replaceable in tests.
var lookupCNAME = net.DefaultResolver.LookupCNAME

// isApex reports a bare registrable domain (example.org): it cannot carry a
// CNAME. Two-part suffixes such as example.co.uk are not caught.
func isApex(domain string) bool {
	return len(strings.Split(strings.Trim(domain, "."), ".")) < 3
}

func printChallenge(w io.Writer, c *client.DomainChallenge, project string) {
	_, _ = fmt.Fprintf(w, "Point it at the platform (if not done yet):\n\n  CNAME  %s  %s\n\n", c.Domain, IngressHost)
	if c.Verified {
		_, _ = fmt.Fprintf(w, "%s is verified.\n", c.Domain)
		return
	}
	_, _ = fmt.Fprintf(w, "%s is not verified yet. Add this record at your DNS provider:\n\n", c.Domain)
	_, _ = fmt.Fprintf(w, "  %s  %s  %s\n\n", c.RecordType, c.RecordName, c.RecordValue)
	_, _ = fmt.Fprintf(w, "then run: heroctl domains verify %s --project %s\n", c.Domain, project)
}

// The states of a CNAME check: the five branches of printCNAMECheck.
const (
	cnameOK          = "ok"
	cnameMissingDot  = "missing_dot"
	cnameWrongTarget = "wrong_target"
	cnameUnresolved  = "unresolved"
	cnameApex        = "apex"
)

// cnameCheck is where a domain points, as this machine sees it.
type cnameCheck struct {
	// State is one of the cname constants.
	State string
	// Target is what the domain resolved to; empty when it did not resolve (or is an apex).
	Target string
	// Err is the lookup error of the unresolved state.
	Err error
}

// checkCNAME looks where the domain points and classifies the answer.
func checkCNAME(ctx context.Context, domain string) cnameCheck {
	if isApex(domain) {
		return cnameCheck{State: cnameApex}
	}
	got, err := lookupCNAME(ctx, domain)
	switch {
	case err != nil:
		return cnameCheck{State: cnameUnresolved, Err: err}
	case strings.EqualFold(got, IngressHost):
		return cnameCheck{State: cnameOK, Target: got}
	case strings.HasPrefix(strings.ToLower(got), IngressHost):
		// ingress.infra-heroes.de.example.org.: the provider appended the zone.
		return cnameCheck{State: cnameMissingDot, Target: got}
	}
	return cnameCheck{State: cnameWrongTarget, Target: got}
}

// printCNAMECheck says where the domain points now, as this machine sees it.
func printCNAMECheck(ctx context.Context, w io.Writer, domain string) {
	printCNAMEResult(w, domain, checkCNAME(ctx, domain))
}

// printCNAMEResult says what a CNAME check found.
func printCNAMEResult(w io.Writer, domain string, c cnameCheck) {
	switch c.State {
	case cnameApex:
		_, _ = fmt.Fprintf(w, "\n%s is a bare domain and cannot be a CNAME. Use a subdomain such as www.%s.\n", domain, domain)
	case cnameUnresolved:
		_, _ = fmt.Fprintf(w, "\nCNAME: %s does not resolve yet (%v).\n", domain, c.Err)
	case cnameOK:
		_, _ = fmt.Fprintf(w, "\nCNAME: %s points at %s. Good.\n", domain, IngressHost)
	case cnameMissingDot:
		_, _ = fmt.Fprintf(w, "\nCNAME: %s points at %s: the dot at the end of %s is missing at your DNS provider.\n", domain, c.Target, IngressHost)
	default:
		_, _ = fmt.Fprintf(w, "\nCNAME: %s points at %s, not at %s.\n", domain, c.Target, IngressHost)
	}
}

// challengeJSONHelp and verifyJSONHelp are the fields of the results of domains
// challenge and domains verify.
const challengeJSONHelp = `one object: domain, project, record_type, record_name, record_value (the TXT record to
add; null once the domain is verified), verified, cname_target (the host to point the domain
at by CNAME, with the dot at the end).`

const verifyJSONHelp = challengeJSONHelp + `
It adds cname: {state, target, error}. state is ok (it points at the platform),
missing_dot (the dot at the end is missing at the DNS provider), wrong_target,
unresolved (error holds the lookup error) or apex (a bare domain cannot be a CNAME);
target is what the domain resolved to, null if it did not.`

// challengeJSON is the result of domains challenge.
type challengeJSON struct {
	Domain      string  `json:"domain"`
	Project     string  `json:"project"`
	RecordType  *string `json:"record_type"`
	RecordName  *string `json:"record_name"`
	RecordValue *string `json:"record_value"`
	Verified    bool    `json:"verified"`
	CNAMETarget string  `json:"cname_target"`
}

func newChallengeJSON(c *client.DomainChallenge, project string) challengeJSON {
	return challengeJSON{
		Domain: c.Domain, Project: project, RecordType: strOrNil(c.RecordType), RecordName: strOrNil(c.RecordName),
		RecordValue: strOrNil(c.RecordValue), Verified: c.Verified, CNAMETarget: IngressHost,
	}
}

// cnameJSON is the CNAME check of domains verify.
type cnameJSON struct {
	State  string  `json:"state"`
	Target *string `json:"target"`
	Error  *string `json:"error"`
}

func newCNAMEJSON(c cnameCheck) cnameJSON {
	out := cnameJSON{State: c.State, Target: strOrNil(c.Target)}
	if c.Err != nil {
		msg := c.Err.Error()
		out.Error = &msg
	}
	return out
}

// domainVerifiedJSON is the result of domains verify.
type domainVerifiedJSON struct {
	challengeJSON
	CNAME cnameJSON `json:"cname"`
}
