package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

func validateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "validate [file]",
		Short: "Check a hero.toml file before you deploy it",
		Long: `Checks a hero.toml deployment configuration file the way "heroctl deploy" does,
without a login, a build or a network request. Defaults to hero.toml in the
current directory if no file is provided.

The check is strict. These are errors, not warnings, and the command exits
non-zero:

  - a key heroctl does not know, such as a misspelled memroy_mb (the message
    suggests memory_mb) or a port written under [app] instead of [deploy];
  - an invalid value: a port outside 1-65535, a health_check_port outside
    0-65535, an HTTP health_path that does not start with "/", a negative
    cpu, memory_mb or replica count, an invalid app name, an environment
    variable name that is not valid, or a malformed [network] rule.

Every problem is listed, one per line, with the file name and the exact key.
The keys under [env] and [labels] are your own and are not checked for
spelling. Run validate before you deploy; "heroctl deploy" runs the same checks
and stops before it builds, pushes or submits anything when one fails.

  heroctl validate
  heroctl validate staging/hero.toml`,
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
				return fmt.Errorf("open file: %w", err)
			}
			defer func() {
				_ = f.Close()
			}()

			if _, _, err := checkHeroFile(fileName, f); err != nil {
				return err
			}

			fmt.Printf("✅ %s is valid.\n", fileName)
			return nil
		},
	}
}
