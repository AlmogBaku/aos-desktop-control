package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

// Build metadata, injected via -ldflags at build time (see the Makefile).
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

// newVersionCmd prints version/commit/build-date to stdout.
func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version, commit, and build date",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "aos-recorder %s (commit %s, built %s)\n", version, commit, date)
			return err
		},
	}
}
