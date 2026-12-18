package cmd

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// runInitQuestions asks for the settings: in the full-screen form when a person sits
// at a terminal, else line by line.
func runInitQuestions(cmd *cobra.Command, deps *Deps, plain bool, name, lang, project string) (initAnswers, error) {
	if !plain && !jsonMode(cmd) && interactive() && os.Getenv("TERM") != "dumb" {
		rates := func() *client.Pricing { return initPricing(cmd.Context(), deps) }
		return runInitForm(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout(), rates, name, lang, project)
	}
	out := progressOut(cmd)
	_, _ = fmt.Fprint(out, "Creating a starter app. Press Enter to take the default in brackets.\n\n")
	return askInitAnswers(newInitPrompter(cmd.InOrStdin(), out), name, lang, project)
}

// printInitPreparation names what has to exist before the first deploy: hero.toml
// only refers to secrets and volumes, and a custom domain needs a DNS record.
func printInitPreparation(out io.Writer, a initAnswers) {
	if len(a.Secrets) > 0 {
		_, _ = fmt.Fprintln(out, "\nBefore the first deploy, set the secrets:")
		for _, s := range a.Secrets {
			_, _ = fmt.Fprintf(out, "  heroctl secrets set %s --project %s\n", s, projectOrPlaceholder(a.Project))
		}
	}
	if len(a.Volumes) > 0 {
		_, _ = fmt.Fprintln(out, "\nBefore the first deploy, create the volumes (--size in GB):")
		for _, v := range a.Volumes {
			_, _ = fmt.Fprintf(out, "  %s\n", initVolumeCommand(v.Name, a.Project))
		}
	}
	if len(a.Domains) > 0 {
		_, _ = fmt.Fprintln(out, "\nBefore the first deploy, set the DNS records of the domains (see: heroctl domains --help):")
		for _, d := range a.Domains {
			_, _ = fmt.Fprintf(out, "  heroctl domains challenge %s --project %s\n", d, projectOrPlaceholder(a.Project))
		}
	}
}
