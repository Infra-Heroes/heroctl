package cmd

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// customDomainLabels hold an app's own domains, comma separated; the second
// is the older spelling.
var customDomainLabels = []string{"hero-custom-domains", "hero.custom_domains"}

// appDomains lists the custom domains of a deployment.
func appDomains(d client.Deployment) []string {
	for _, l := range customDomainLabels {
		if v := d.Labels[l]; v != "" {
			var out []string
			for _, s := range strings.Split(v, ",") {
				if s = strings.TrimSpace(s); s != "" {
					out = append(out, s)
				}
			}
			return out
		}
	}
	return nil
}

// DomainRow is one domain of a project: the platform's or a custom one.
type DomainRow struct {
	Domain, App, Kind string
}

// projectDomains lists every address of the project's apps, newest
// deployment of each app only.
func projectDomains(ds []client.Deployment) []DomainRow {
	latest := map[string]client.Deployment{}
	for _, d := range ds {
		if cur, ok := latest[d.AppName]; !ok || d.CreatedAt > cur.CreatedAt {
			latest[d.AppName] = d
		}
	}
	var rows []DomainRow
	for _, d := range latest {
		if d.Hostname != "" {
			rows = append(rows, DomainRow{d.Hostname, d.AppName, "platform"})
		}
		for _, dom := range appDomains(d) {
			rows = append(rows, DomainRow{dom, d.AppName, "custom"})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Domain < rows[j].Domain })
	return rows
}

func domainsListCmd(deps *Deps) *cobra.Command {
	var project string
	c := &cobra.Command{
		Use:   "list --project <project>",
		Short: "List the addresses of the project's apps, the platform's and your own",
		Long: longWithJSON("List the addresses of the project's apps, the platform's and your own.",
			`an array (empty: []), one object per address: domain, app_name, kind (platform or custom),
url (https://<domain>).`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := resolveProject(cmd.Context(), deps, project)
			if err != nil {
				return err
			}
			ds, err := deps.Client.ListDeployments(cmd.Context(), p.ID)
			if err != nil {
				return fmt.Errorf("list deployments: %w", err)
			}
			rows := projectDomains(ds)
			if jsonMode(cmd) {
				out := make([]domainRowJSON, 0, len(rows))
				for _, r := range rows {
					out = append(out, domainRowJSON{Domain: r.Domain, AppName: r.App, Kind: r.Kind, URL: "https://" + r.Domain})
				}
				return writeJSON(cmd, out)
			}
			if len(rows) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No addresses. Apps get one when they are deployed with a port.")
				return nil
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "DOMAIN\tAPP\tKIND")
			for _, r := range rows {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", r.Domain, r.App, r.Kind)
			}
			return w.Flush()
		},
	}
	c.Flags().StringVar(&project, "project", "", "Project name (required)")
	_ = c.MarkFlagRequired("project")
	return markJSON(c)
}

// domainRowJSON is one address of domains list.
type domainRowJSON struct {
	Domain  string `json:"domain"`
	AppName string `json:"app_name"`
	Kind    string `json:"kind"`
	URL     string `json:"url"`
}

// chooseReplica asks which of several running replicas to connect to.
func chooseReplica(in io.Reader, out io.Writer, replicas []string) (string, error) {
	if len(replicas) == 0 {
		return "", fmt.Errorf("no replica is running")
	}
	_, _ = fmt.Fprintln(out, "Several replicas run:")
	for i, r := range replicas {
		_, _ = fmt.Fprintf(out, "  %d) %s\n", i+1, r)
	}
	_, _ = fmt.Fprintf(out, "Which one? [1-%d] ", len(replicas))
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("no replica chosen")
	}
	n, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || n < 1 || n > len(replicas) {
		return "", fmt.Errorf("no replica %q", strings.TrimSpace(line))
	}
	return replicas[n-1], nil
}
