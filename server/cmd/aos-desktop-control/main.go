// Command aos-desktop-control gives AI agents and people a browser in a container, on demand (README.md).
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/config"
)

// Set when the program is built.
var (
	version = "dev"
	commit  = "none"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := newRootCmd().ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "aos-desktop-control:", err)
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "aos-desktop-control",
		Short: "Browsers and desktops on demand for AI agents and people, over MCP",
		Long: `aos-desktop-control is an MCP server that opens a browser in a container when a chat needs one, lets the
agent or a person control it, records what the person does, and deletes the container afterwards.
Every setting is an AOS_DESKTOP_* environment variable (README.md).`,
		Version:       fmt.Sprintf("%s (%s)", version, commit),
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			v := viper.New()
			if err := config.Bind(v); err != nil {
				return err
			}
			cfg, err := config.Load(v)
			if err != nil {
				return err
			}
			return serve(cmd.Context(), cfg)
		},
	}
}
