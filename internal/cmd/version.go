package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/build"
)

func versionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print the heroctl version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if jsonMode(cmd) {
				return writeJSON(cmd, versionJSON{Version: build.Version})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "heroctl %s\n", build.Version)
			return nil
		},
	}
	return withJSON(cmd, "one object: version (a release tag such as v1.2.3, or \"dev\" for a local build).")
}
