package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/spf13/cobra"
)

func validateCmd(deps *Deps) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "validate [file]",
		Short: "Check a hero.toml file before you deploy it",
		Long: `Checks a hero.toml deployment configuration file the way "heroctl deploy" does,
without a login, a build or a network request. Defaults to hero.toml in the
current directory if no file is provided.

With --project it also asks the platform whether the project has the secrets and
volumes the file refers to, which the deploy would stop on. That needs a login; the
project of an active workspace is not used.

The check is strict. These are errors, not warnings, and the command exits
non-zero:

  - a key heroctl does not know, such as a misspelled memroy_mb (the message
    suggests memory_mb) or a port written under [app] instead of [deploy];
  - an invalid value: a port outside 1-65535, a health_check_port outside
    0-65535, an HTTP health_path that does not start with "/", a negative
    cpu, memory_mb or replica count, an invalid app name, an environment
    variable name that is not valid, a "secret:NAME" whose NAME cannot be a secret's,
    or a malformed [network] rule.

Every problem is listed, one per line, with the file name and the exact key.
A bare domain under custom_domains and a missing Dockerfile next to the file are
warnings: the file is still valid. The keys under [env] and [labels] are your own
and are not checked for spelling. Run validate before you deploy; "heroctl deploy" runs the same checks
and stops before it builds, pushes or submits anything when one fails.

  heroctl validate
  heroctl validate staging/hero.toml
  heroctl validate --project my-project`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fileName := "hero.toml"
			if len(args) > 0 {
				fileName = args[0]
			}

			path, err := filepath.Abs(fileName)
			if err != nil {
				return fmt.Errorf("resolve path: %w", err)
			}

			f, err := os.Open(path) // #nosec G304 -- opening the file the user named is the command
			if err != nil {
				return missingHeroFile(err, fileName)
			}
			defer func() {
				_ = f.Close()
			}()
			raw, err := io.ReadAll(f)
			if err != nil {
				return fmt.Errorf("%s: read: %w", fileName, err)
			}

			cfg, _, checkErr := checkHeroFile(cmd.ErrOrStderr(), fileName, bytes.NewReader(raw))
			if checkErr == nil && !hasDockerfile(filepath.Dir(path)) {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: no Dockerfile next to %s; 'heroctl deploy' needs one, unless you give it an image with --image.\n", fileName)
			}
			if checkErr == nil && project != "" {
				if err := deps.ensureClient(cmd); err != nil {
					return err
				}
				checkErr = checkAgainstProject(cmd.Context(), deps, fileName, project, cfg)
			}
			if jsonMode(cmd) {
				// The file was read: its problems are the result, and the command still fails.
				if werr := writeJSON(cmd, newValidateJSON(fileName, raw, checkErr)); werr != nil {
					return werr
				}
			}
			if checkErr != nil {
				return checkErr
			}
			if !jsonMode(cmd) {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "✅ %s is valid.\n", fileName)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Also check that this project has the secrets and volumes of the file (needs a login)")
	return withJSON(noWorkspaceProject(cmd), "one object: file, valid, app_name (null when it cannot be read) and errors, one text per problem (an empty array when\n"+
		"the file is valid). A file with problems is still printed, and the command then exits 1 with the problems on stderr too; a file\n"+
		"that cannot be read at all prints nothing on stdout.")
}

// newValidateJSON is the result of validating the hero.toml in raw, checkErr being what
// the check found (nil: nothing).
func newValidateJSON(file string, raw []byte, checkErr error) validateJSON {
	out := validateJSON{File: file, Valid: checkErr == nil, Errors: []string{}}
	if checkErr != nil {
		for _, line := range strings.Split(checkErr.Error(), "\n") {
			if strings.TrimSpace(line) != "" {
				out.Errors = append(out.Errors, line)
			}
		}
	}
	// The name is read on its own: a file with other problems can still have one.
	var probe struct {
		App struct {
			Name string `toml:"name"`
		} `toml:"app"`
	}
	if toml.Unmarshal(raw, &probe) == nil {
		out.AppName = strOrNil(probe.App.Name)
	}
	return out
}

// missingHeroFile says what to do about a file that is not there.
func missingHeroFile(err error, file string) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s not found; run this in your app's directory, name the file, or create one with: heroctl init", file)
	}
	return fmt.Errorf("read %s: %w", file, err)
}
