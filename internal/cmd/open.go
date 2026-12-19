package cmd

import (
	"fmt"
	"hash/crc32"
	"net/url"

	"github.com/spf13/cobra"
)

// consoleURL is the platform's web console.
const consoleURL = "https://platform.infra-heroes.de"

// browse opens a page in the browser; a variable so tests open none.
var browse = openBrowser

// consolePage is the console's page of an app. The number is the one the console
// derives from the project and the app (hero-platform, instance_key).
func consolePage(projectID, app string) string {
	n := crc32.ChecksumIEEE([]byte(projectID+"/"+app)) & 0x7FFFFFFF
	if n == 0 {
		n = 1
	}
	return fmt.Sprintf("%s/deployments/%d", consoleURL, n)
}

func openCmd(deps *Deps) *cobra.Command {
	var projectName string
	var console, printOnly bool
	cmd := &cobra.Command{
		Use:   "open <app>",
		Short: "Open an app, or its page in the console, in the browser",
		Long: `Opens the address of an app in your browser: your own domain if it has one, else the
platform's. With --console it opens the app's page in the web console instead.

The address is printed too. With --print, with --json and without a terminal nothing is
opened.`,
		Example: "  heroctl open my-app --project my-project\n  heroctl open my-app --project my-project --console\n" +
			"  curl -I $(heroctl open my-app --project my-project --print)",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			project, err := resolveProject(cmd.Context(), deps, projectName)
			if err != nil {
				return err
			}
			d, err := deps.Client.GetDeployment(cmd.Context(), project.ID, args[0])
			if err != nil {
				return fmt.Errorf("get deployment: %w", err)
			}
			address := consolePage(project.ID, d.AppName)
			if !console {
				host := d.Hostname
				if own := appDomains(*d); len(own) > 0 {
					host = own[0]
				}
				if host == "" || d.ServiceScope == "internal" {
					return fmt.Errorf("%s has no public address; its page in the console: heroctl open %s --project %s --console", args[0], args[0], projectName)
				}
				address = (&url.URL{Scheme: "https", Host: host}).String()
			}
			opened := false
			if !printOnly && !jsonMode(cmd) && interactive() {
				if err := browse(address); err != nil {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "No browser could be opened (%v); open the address yourself.\n", err)
				} else {
					opened = true
				}
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, openJSON{AppName: d.AppName, Project: projectName, URL: address, Console: console})
			}
			if opened {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Opening %s\n", address)
				return nil
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), address)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "Project name (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.Flags().BoolVar(&console, "console", false, "Open the app's page in the web console")
	cmd.Flags().BoolVar(&printOnly, "print", false, "Only print the address")
	return withJSON(cmd, "one object: app_name, project, url and console (whether url is the page in the web console).")
}

type openJSON struct {
	AppName string `json:"app_name"`
	Project string `json:"project"`
	URL     string `json:"url"`
	Console bool   `json:"console"`
}
