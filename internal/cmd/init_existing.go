package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/toml"
)

// initDetectedJSON says what init --existing found and where.
type initDetectedJSON struct {
	Reason       string  `json:"reason"`
	Port         int     `json:"port"`
	PortSource   string  `json:"port_source"`
	HealthPath   *string `json:"health_path"`
	HealthSource *string `json:"health_source"`
	Dockerfile   string  `json:"dockerfile"`
}

// checkExistingFlags refuses the options that only make sense for a new app.
func checkExistingFlags(cmd *cobra.Command) error {
	for _, f := range []string{"lang", "force", "interactive", "plain"} {
		if cmd.Flags().Changed(f) {
			return fmt.Errorf("--existing does not go with --%s: it reads the app's files and never overwrites one", f)
		}
	}
	return nil
}

// runInitExisting writes what an app that is already there lacks for its first deploy:
// hero.toml, and a Dockerfile with its .dockerignore when there is none.
func runInitExisting(cmd *cobra.Command, dir, abs, name, project string) error {
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	if _, err := os.Lstat(filepath.Join(abs, "hero.toml")); err == nil {
		return errors.New("hero.toml exists already: this app is set up. Check it with: heroctl validate")
	}
	d, err := detectApp(abs)
	if err != nil {
		return err
	}
	heroToml := renderExisting(name, d)
	// The generated hero.toml has to be one the CLI itself accepts.
	if _, err := toml.Parse(strings.NewReader(heroToml)); err != nil {
		return fmt.Errorf("internal error: the generated hero.toml is invalid: %w", err)
	}
	files := []struct{ rel, text string }{{"hero.toml", heroToml}}
	res := initDetectedJSON{Reason: d.Why, Port: d.Port, PortSource: d.PortFrom, HealthPath: strOrNil(d.Health), HealthSource: strOrNil(d.HealthFrom), Dockerfile: "kept"}
	if d.Dockerfile != "" {
		res.Dockerfile = "written"
		files = append(files, struct{ rel, text string }{"Dockerfile", d.Dockerfile})
		if _, err := os.Lstat(filepath.Join(abs, ".dockerignore")); err != nil {
			files = append(files, struct{ rel, text string }{".dockerignore", existingDockerignore})
		}
	}

	out := progressOut(cmd)
	printDetected(out, d)
	result := initJSON{Name: name, Lang: d.Lang, Directory: abs, Project: strOrNil(project), Files: []string{}, Detected: &res}
	for _, f := range files {
		if err := writeNewFile(filepath.Join(abs, f.rel), f.text); err != nil {
			if jsonMode(cmd) && len(result.Files) > 0 {
				result.Error = strOrNil(err.Error())
				return errors.Join(writeJSON(cmd, result), err)
			}
			return err
		}
		result.Files = append(result.Files, f.rel)
		_, _ = fmt.Fprintf(out, "Wrote %s\n", f.rel)
	}
	if d.Dockerfile == "" {
		_, _ = fmt.Fprintln(out, "Kept Dockerfile as it is")
	}
	_, _ = fmt.Fprintln(out, "\nNext: look at the files, then")
	if dir != "." {
		_, _ = fmt.Fprintf(out, "  cd %s\n", dir)
	}
	p := projectOrPlaceholder(project)
	_, _ = fmt.Fprintf(out, "  heroctl estimate\n  heroctl deploy --project %s\n  heroctl ci github --project %s     deploy on every push\n", p, p)
	if jsonMode(cmd) {
		return writeJSON(cmd, result)
	}
	return nil
}

func printDetected(out io.Writer, d *detected) {
	_, _ = fmt.Fprintf(out, "Found:  %s app (%s)\nPort:   %d (%s)\n", d.Lang, d.Why, d.Port, d.PortFrom)
	if d.Health == "" {
		_, _ = fmt.Fprint(out, "Health: no path found in the source, so the check only connects to the port\n\n")
		return
	}
	_, _ = fmt.Fprintf(out, "Health: %s (%s)\n\n", d.Health, d.HealthFrom)
}

// renderExisting is the hero.toml of an app that is already there: it names no
// variables, because init does not know them.
func renderExisting(name string, d *detected) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[app]\nname = %q\n\n[deploy]\ncpu = 1\nmemory_mb = %d\n# From %s.\nport = %d\n", name, d.MemoryMB, d.PortFrom, d.Port)
	if d.Health != "" {
		fmt.Fprintf(&b, "# From %s.\nhealth_path = %q\n", d.HealthFrom, d.Health)
	} else {
		b.WriteString("# No health check path was found, so the check only connects to the port. If the app has\n" +
			"# one, name it here and remove health_check_type: the check then also notices an app that hangs.\n" +
			"health_path = \"/\"\nhealth_check_type = \"tcp\"\n")
	}
	b.WriteString("\n# Variables of the app. A secret is set with: heroctl secrets set NAME --project <project>\n# [env]\n# LOG_LEVEL = \"info\"\n# API_KEY = \"secret:API_KEY\"\n")
	return b.String()
}

// writeNewFile writes a file that is not there yet, also when one appears in between.
func writeNewFile(path, text string) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) // #nosec G302 G304 -- files of a repository, in the directory the user names
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	_, err = io.WriteString(f, text)
	return err
}
